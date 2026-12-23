package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// Keep only the edges needed by admission, not a second copy of the
// designs. A stage can have many tickets, and a ticket many stages.
const waitSchema = `
CREATE TABLE IF NOT EXISTS plan_waits (
 plan TEXT NOT NULL REFERENCES plans(revision), ticket TEXT NOT NULL,
 stage TEXT NOT NULL, output TEXT NOT NULL, prerequisites TEXT NOT NULL,
 PRIMARY KEY(plan,ticket,stage)
);
CREATE TABLE IF NOT EXISTS detail_waits (
 revision TEXT PRIMARY KEY NOT NULL REFERENCES ticket_details(revision),
 plans TEXT NOT NULL, bindings TEXT NOT NULL
);`

func indexPlanWaits(tx *sql.Tx, ref string, p ImplementationPlan, d FunctionalDesign) error {
	deps := map[string][]string{}
	for _, stage := range d.Stages {
		deps[stage.Stage] = stage.Requires
	}
	add := func(id, name string) error {
		requires, ok := deps[name]
		if !ok {
			return ErrChanged
		}
		data, err := json.Marshal(requires)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO plan_waits(plan,ticket,stage,output,prerequisites) VALUES(?,?,?,?,?)`, ref, id, name, p.Output, string(data))
		return err
	}
	for _, ticket := range p.Tickets {
		for _, stage := range append([]string{ticket.Stage}, ticket.Also...) {
			if err := add(ticket.Ticket, stage); err != nil {
				return err
			}
		}
	}
	for _, link := range p.Shared {
		if err := add(link.Ticket, link.Stage); err != nil {
			return err
		}
	}
	return nil
}

// Older plans predate the stage edge index. Build it on writable use only,
// from retained material outside the transaction. Never guess lost edges.
func (s *Store) ensurePlanWaits() error {
	for {
		var ref string
		err := s.db.QueryRow(`SELECT revision FROM effective_plans WHERE NOT EXISTS(SELECT 1 FROM plan_waits WHERE plan=revision)`).Scan(&ref)
		if errors.Is(err, sql.ErrNoRows) {
			return s.ensureDetailWaits()
		}
		if err != nil {
			return err
		}
		text, err := s.project.Revision(ref)
		if err != nil {
			return err
		}
		var p ImplementationPlan
		if err = json.Unmarshal([]byte(text), &p); err != nil {
			return err
		}
		text, err = s.project.Revision(p.Output)
		if err != nil {
			return err
		}
		var d FunctionalDesign
		if err = json.Unmarshal([]byte(text), &d); err != nil {
			return err
		}
		if err = s.change(func(tx *sql.Tx) error {
			var present bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM plan_waits WHERE plan=?)`, ref).Scan(&present); err != nil || present {
				return err
			}
			return indexPlanWaits(tx, ref, p, d)
		}); err != nil {
			return err
		}
	}
}

// Distinguish identically named capabilities in different designs. Only
// apply a binding while this exact set of plans still covers the ticket.
func indexDetailWaits(tx *sql.Tx, ref string, d TicketDetail) error {
	plans, err := json.Marshal(d.Plans)
	if err != nil {
		return err
	}
	bindings, err := json.Marshal(d.RequiresStages)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO detail_waits(revision,plans,bindings) VALUES(?,?,?) ON CONFLICT DO NOTHING`, ref, string(plans), string(bindings))
	return err
}

func (s *Store) ensureDetailWaits() error {
	for {
		var ref, request string
		err := s.db.QueryRow(`SELECT revision,request FROM ticket_details d
   WHERE NOT EXISTS(SELECT 1 FROM detail_waits w WHERE w.revision=d.revision)
   AND NOT EXISTS(SELECT 1 FROM ticket_details n WHERE n.ticket=d.ticket AND n.previous=d.revision)`).Scan(&ref, &request)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		raw, err := s.project.Revision(request)
		if err != nil {
			return err
		}
		var d TicketDetail
		if err = json.Unmarshal([]byte(raw), &d); err != nil {
			return err
		}
		if err = s.change(func(tx *sql.Tx) error { return indexDetailWaits(tx, ref, d) }); err != nil {
			return err
		}
	}
}

// A stale detail must neither bind dependencies nor count as prepared work.
const currentDetails = `SELECT d.ticket,w.bindings FROM ticket_details d JOIN detail_waits w USING(revision)
 WHERE NOT EXISTS(SELECT 1 FROM ticket_details n WHERE n.ticket=d.ticket AND n.previous=d.revision)
 AND (SELECT json_group_array(current) FROM (SELECT p.current FROM json_each(w.plans) j
 LEFT JOIN order_plans p ON p.pinned=j.value AND p.ticket=d.ticket ORDER BY p.current))=(SELECT json_group_array(plan) FROM (SELECT DISTINCT x.plan FROM plan_waits x
 JOIN effective_plans p ON p.revision=x.plan WHERE x.ticket=d.ticket ORDER BY x.plan))`

func boundStages(tx *sql.Tx) (map[string]map[string]string, error) {
	rows, err := tx.Query(currentDetails)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]map[string]string{}
	for rows.Next() {
		var ticket, raw string
		if err = rows.Scan(&ticket, &raw); err != nil {
			return nil, err
		}
		var deps []StageRef
		if err = json.Unmarshal([]byte(raw), &deps); err != nil {
			return nil, err
		}
		result[ticket] = map[string]string{}
		for _, dep := range deps {
			result[ticket][dep.Stage] = dep.Revision
		}
	}
	return result, rows.Err()
}

// Finishing an implementation and accepting a capability are distinct
// events. A shared implementation removes a launch wait, never an
// acceptance wait. Keep both in the same graph to detect mixed cycles.
type waitNode struct {
	ticket string
	stage  StageRef
}

func addStageWaits(tx *sql.Tx, graph map[waitNode][]waitNode) error {
	rows, err := tx.Query(`SELECT w.ticket,w.stage,w.output,w.prerequisites FROM plan_waits w
 JOIN effective_plans p ON p.revision=w.plan`)
	if err != nil {
		return err
	}
	defer rows.Close()
	providers := map[string]map[string][]string{}
	type need struct {
		ticket   string
		from     StageRef
		required string
	}
	var needs []need
	for rows.Next() {
		var ticket, name, output, raw string
		if err = rows.Scan(&ticket, &name, &output, &raw); err != nil {
			return err
		}
		if providers[name] == nil {
			providers[name] = map[string][]string{}
		}
		providers[name][output] = append(providers[name][output], ticket)
		stage := waitNode{stage: StageRef{name, output}}
		graph[stage] = append(graph[stage], waitNode{ticket: ticket})
		var deps []string
		if err = json.Unmarshal([]byte(raw), &deps); err != nil {
			return err
		}
		for _, dep := range deps {
			needs = append(needs, need{ticket, stage.stage, dep})
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	bindings, err := boundStages(tx)
	if err != nil {
		return err
	}
	for _, n := range needs {
		versions := providers[n.required]
		version := bindings[n.ticket][n.required]
		if version == "" {
			// The same design or this ticket's own coverage binds a namesake.
			if len(versions[n.from.Revision]) != 0 {
				version = n.from.Revision
			} else {
				for output, ids := range versions {
					if len(versions) == 1 || slices.Contains(ids, n.ticket) {
						if version != "" {
							return errors.New("ambiguous capability supplied by one ticket: " + n.required)
						}
						version = output
					}
				}
			}
		}
		suppliers := versions[version]
		if len(suppliers) == 0 {
			continue // unresolved until a plan or explicit detail
		}
		from := waitNode{stage: n.from}
		to := waitNode{stage: StageRef{n.required, version}}
		graph[from] = append(graph[from], to)
		if !slices.Contains(suppliers, n.ticket) {
			ticket := waitNode{ticket: n.ticket}
			graph[ticket] = append(graph[ticket], to)
		}
	}
	return nil
}

// A prepared stage waits for its ordinary members, never for a fix issued
// after acceptance. A claimed planner ticket already has its planned edges.
func addPreparedWaits(tx *sql.Tx, graph map[waitNode][]waitNode) error {
	rows, err := tx.Query(`SELECT details FROM tickets WHERE NOT EXISTS(SELECT 1 FROM normal_claims c WHERE c.ticket=tickets.ticket)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var o Order
		if err = json.Unmarshal([]byte(raw), &o); err != nil {
			return err
		}
		node := waitNode{ticket: o.Ticket}
		graph[node] = nil
		if o.PostAcceptance == nil {
			stage := waitNode{stage: StageRef{o.Stage, o.Revision}}
			graph[stage] = append(graph[stage], node)
		}
		for _, dep := range o.Requires {
			graph[node] = append(graph[node], waitNode{ticket: dep})
		}
		for _, ref := range o.RequiresStages {
			graph[node] = append(graph[node], waitNode{stage: ref})
		}
	}
	return rows.Err()
}
