package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"gui2/internal/project"
)

// Requires names implementation tickets, not capabilities or preferences in
// the suggested sequence. The designer's stage prerequisites remain separate.
type PlannedTicket struct {
	Ticket, Stage, Title, Description, Size string
	// Also covers the other named stages of this design with the same
	// implementation. Each stage retains its own acceptance criteria.
	Also     []string `json:",omitempty"`
	Requires []string `json:",omitempty"`
}

type ImplementationPlan struct {
	Shared []SharedCoverage `json:",omitempty"`
	PlanningRequest
	Previous                                    string `json:",omitempty"`
	Sequence, Parallel, Verification, Alignment string
	Tickets                                     []PlannedTicket
}

type PlanReceipt struct{ Job, Revision, Previous, Recorded string }

// Keep the full plan in Project. Index identifiers and dependency edges for
// Work independently of executable orders. Recording a plan creates none.
const planSchema = `
CREATE TABLE IF NOT EXISTS plans (
 revision TEXT PRIMARY KEY NOT NULL, job TEXT NOT NULL REFERENCES planner_assignments(job),
 previous TEXT NOT NULL, recorded TEXT NOT NULL, UNIQUE(job,previous)
);
CREATE TABLE IF NOT EXISTS plan_tickets (
 revision TEXT NOT NULL REFERENCES plans(revision), ticket TEXT NOT NULL,
 stage TEXT NOT NULL, requires TEXT NOT NULL, PRIMARY KEY(revision,ticket)
);
CREATE VIEW IF NOT EXISTS current_plans AS SELECT p.* FROM plans p
 WHERE NOT EXISTS (SELECT 1 FROM plans n WHERE n.previous=p.revision AND n.job=p.job);
-- current_plans keeps the final revision of each job for recovery. A design
-- correction creates a different job under the same design release. Only
-- retire the older graph once a later assignment has recorded its plan.
CREATE VIEW IF NOT EXISTS effective_plans AS ` + effectivePlans + `;
-- Consecutive narrative edits keep the same executable orders. Never
-- substitute a new release, ticket definition or sharing relationship.
CREATE TABLE IF NOT EXISTS plan_continuity (
 revision TEXT PRIMARY KEY NOT NULL REFERENCES plans(revision), basis TEXT NOT NULL REFERENCES plans(revision)
);
CREATE VIEW IF NOT EXISTS order_plans AS
 SELECT old.revision AS pinned, cur.revision AS current FROM plans old
 JOIN effective_plans cur USING(job)
 LEFT JOIN plan_continuity a ON a.revision=old.revision
 LEFT JOIN plan_continuity b ON b.revision=cur.revision
 WHERE coalesce(a.basis,old.revision)=coalesce(b.basis,cur.revision);`

// Read-only inspection must also work before a writable schema upgrade.
const effectivePlans = `
 SELECT p.*,r.source FROM current_plans p JOIN planner_assignments a USING(job)
 JOIN planning_reviews r ON a.release=r.ref
 WHERE NOT EXISTS (SELECT 1 FROM planner_assignments n JOIN planning_reviews nr ON nr.ref=n.release
 JOIN current_plans np ON np.job=n.job WHERE nr.source=r.source AND n.rowid>a.rowid)`
const inspectPlans = `WITH effective_plans AS (` + effectivePlans + `) `

func plannerFor(q queryer, actor project.Session, request PlanningRequest) error {
	var ok bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_turns a
 JOIN planning_reviews r ON a.release=r.ref JOIN initial_launches l ON l.job=?
 WHERE l.home=? AND l.session=? AND a.job=? AND a.release=? AND r.output=?
 AND (l.evidence=a.evidence OR EXISTS(SELECT 1 FROM planner_recalls c WHERE c.evidence=a.evidence AND c.confirmed IS NOT NULL)))`, Planner, actor.Home, actor.ID, request.Job, request.Release, request.Output).Scan(&ok)
	if err == nil && !ok {
		return ErrAuthority
	}
	return err
}

func (p ImplementationPlan) validate(design FunctionalDesign) error {
	covered := make(map[string]bool)
	for _, stage := range design.Stages {
		covered[stage.Stage] = false
	}
	seen := make(map[string]bool)
	for _, t := range p.Tickets {
		if !completeRefs(t.Ticket, t.Stage, t.Title, t.Description, t.Size) || seen[t.Ticket] {
			return errors.New("distinct, complete planned tickets required")
		}
		seen[t.Ticket] = true
		stages := map[string]bool{}
		for _, stage := range append([]string{t.Stage}, t.Also...) {
			if _, ok := covered[stage]; !ok || stages[stage] {
				return fmt.Errorf("unknown or repeated stage: %s", stage)
			}
			stages[stage] = true
			covered[stage] = true
		}
		for _, dep := range t.Requires {
			if !completeRefs(dep) || dep == t.Ticket {
				return fmt.Errorf("invalid ticket prerequisite for %s", t.Ticket)
			}
		}
	}
	shared := map[[2]string]bool{}
	for _, link := range p.Shared {
		key := [2]string{link.Stage, link.Ticket}
		if _, ok := covered[link.Stage]; !ok || !completeRefs(link.Ticket, link.Plan) || seen[link.Ticket] || shared[key] {
			return errors.New("shared coverage must name a distinct existing ticket, its plan and a local stage")
		}
		shared[key] = true
		covered[link.Stage] = true
	}
	for _, stage := range design.Stages {
		if !covered[stage.Stage] {
			return fmt.Errorf("uncovered stage: %s", stage.Stage)
		}
	}
	return nil
}

func planReceipt(q queryer, revision string) (PlanReceipt, error) {
	var r PlanReceipt
	err := q.QueryRow(`SELECT job,revision,previous,recorded FROM plans WHERE revision=?`, revision).Scan(&r.Job, &r.Revision, &r.Previous, &r.Recorded)
	return r, err
}

// RecordPlan accepts an in-flight result even during pause or a source
// change. The assignment keeps its impact flag. No review or implementation
// permission follows from a recorded professional check.
func (s *Store) RecordPlan(actor project.Session, p ImplementationPlan) (PlanReceipt, error) {
	// A later recheck must not hide an earlier receipt from this session.
	var assigned bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_assignments a JOIN initial_launches l ON l.job=?
 WHERE l.home=? AND l.session=? AND a.job=?)`, Planner, actor.Home, actor.ID, p.Job).Scan(&assigned); err != nil {
		return PlanReceipt{}, err
	}
	if !assigned {
		return PlanReceipt{}, ErrAuthority
	}
	data, err := json.Marshal(p)
	if err != nil {
		return PlanReceipt{}, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return PlanReceipt{}, err
	}
	if prior, err := planReceipt(s.db, ref); !errors.Is(err, sql.ErrNoRows) {
		return prior, err
	}
	if err := plannerFor(s.db, actor, p.PlanningRequest); err != nil {
		return PlanReceipt{}, err
	}
	text, err := s.project.Revision(p.Output)
	if err != nil {
		return PlanReceipt{}, err
	}
	var d FunctionalDesign
	if err = json.Unmarshal([]byte(text), &d); err != nil {
		return PlanReceipt{}, err
	}
	if err = p.validate(d); err != nil {
		return PlanReceipt{}, err
	}
	unchanged, sameOrders, err := s.unchangedTickets(p)
	if err != nil {
		return PlanReceipt{}, err
	}
	sources, err := s.sharedSources(p)
	if err != nil {
		return PlanReceipt{}, err
	}
	if err = s.ensurePlanWaits(); err != nil {
		return PlanReceipt{}, err
	}
	var receipt PlanReceipt
	err = s.change(func(tx *sql.Tx) error {
		if err := plannerFor(tx, actor, p.PlanningRequest); err != nil {
			return err
		}
		prior, err := planReceipt(tx, ref)
		if err == nil {
			receipt = prior
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var current string
		err = tx.QueryRow(`SELECT revision FROM current_plans WHERE job=?`, p.Job).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current != p.Previous {
			return ErrStale
		}
		// A first result or a confirmed recheck may already be in flight.
		// Later amendments cannot displace the version a new release will
		// revisit. Historical receipt replay was resolved above.
		if current != "" {
			var expected string
			if err = tx.QueryRow(`SELECT coalesce(previous,'') FROM planner_turns WHERE job=?`, p.Job).Scan(&expected); err != nil {
				return err
			}
			if expected != current {
				if err := checkCurrentPlanning(tx, p.PlanningRequest); err != nil {
					return err
				}
			}
		}
		receipt = PlanReceipt{p.Job, ref, p.Previous, now()}
		if _, err = tx.Exec(`INSERT INTO plans(job,revision,previous,recorded) VALUES(?,?,?,?)`, p.Job, ref, p.Previous, receipt.Recorded); err != nil {
			return err
		}
		var source string
		if err = tx.QueryRow(`SELECT source FROM effective_plans WHERE revision=?`, ref).Scan(&source); errors.Is(err, sql.ErrNoRows) {
			return ErrStale
		} else if err != nil {
			return err
		}
		for _, item := range p.Tickets {
			var conflict bool
			err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM plan_tickets t JOIN plans p USING(revision)
    JOIN planner_assignments a ON a.job=p.job JOIN planning_reviews r ON r.ref=a.release
    WHERE t.ticket=? AND (r.source<>? OR t.stage<>?)) OR EXISTS(SELECT 1 FROM tickets t WHERE t.ticket=? AND NOT EXISTS(SELECT 1 FROM normal_claims n WHERE n.ticket=t.ticket))`, item.Ticket, source, item.Stage, item.Ticket).Scan(&conflict)
			if err != nil {
				return err
			}
			if conflict {
				return fmt.Errorf("%w: ticket %s belongs to different work", ErrChanged, item.Ticket)
			}
			deps, err := json.Marshal(item.Requires)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(`INSERT INTO plan_tickets(revision,ticket,stage,requires) VALUES(?,?,?,?)`, ref, item.Ticket, item.Stage, string(deps)); err != nil {
				return err
			}
		}
		if sameOrders {
			if _, err = tx.Exec(`INSERT INTO plan_continuity(revision,basis) VALUES(?,coalesce((SELECT basis FROM plan_continuity WHERE revision=?2),?2))`, ref, p.Previous); err != nil {
				return err
			}
		}
		for _, ticket := range unchanged {
			if _, err = tx.Exec(`INSERT INTO ticket_continuity(revision,ticket,basis)
 SELECT ?,ticket,basis FROM ticket_versions WHERE revision=? AND ticket=?`, ref, p.Previous, ticket); err != nil {
				return err
			}
		}
		if err = recordSharing(tx, ref, p.Shared, sources); err != nil {
			return err
		}
		if err = indexPlanWaits(tx, ref, p, d); err != nil {
			return err
		}
		if err = preserveClaims(tx); err != nil {
			return err
		}
		return planDependencies(tx)
	})
	if err != nil {
		return PlanReceipt{}, err
	}
	return receipt, nil
}

func planDependencies(tx *sql.Tx) error { return checkDependencies(tx, "") }

// A plan must resolve its prerequisites. A newly prepared order may refer
// forward, but cannot close a cycle, even before the first plan exists.
func checkDependencies(tx *sql.Tx, prepared string) error {
	// Prepared orders may refer forward to work not yet entered. Once
	// an ID belongs to a plan, however, only a plan may supply it.
	var missing string
	err := tx.QueryRow(`SELECT dep.value FROM tickets t, json_each(t.details,'$.Requires') dep
 WHERE EXISTS(SELECT 1 FROM plan_tickets WHERE ticket=dep.value)
 AND NOT EXISTS(SELECT 1 FROM plan_tickets JOIN effective_plans USING(revision) WHERE ticket=dep.value)`).Scan(&missing)
	if err == nil {
		return fmt.Errorf("prepared order requires removed planned ticket: %s", missing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	rows, err := tx.Query(`SELECT ticket,requires FROM plan_tickets JOIN effective_plans USING(revision)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	graph := map[waitNode][]waitNode{}
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		var deps []string
		if err = json.Unmarshal([]byte(raw), &deps); err != nil {
			return err
		}
		node := waitNode{ticket: id}
		graph[node] = nil
		for _, dep := range deps {
			graph[node] = append(graph[node], waitNode{ticket: dep})
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = addStageWaits(tx, graph); err != nil {
		return err
	}
	// Check all planned roots strictly first. Only the changed prepared
	// order can introduce a new prepared-only cycle; an unrelated historical
	// cycle should not block an independent order or its repair.
	roots := make([]waitNode, 0, len(graph))
	for node := range graph {
		roots = append(roots, node)
	}
	if err = addPreparedWaits(tx, graph); err != nil {
		return err
	}
	visiting, done := map[waitNode]bool{}, map[waitNode]bool{}
	var check func(waitNode, bool) error
	check = func(id waitNode, forward bool) error {
		if done[id] {
			return nil
		}
		deps, ok := graph[id]
		if !ok {
			if forward || id.stage.Stage != "" {
				return nil
			}
			return fmt.Errorf("unknown planned prerequisite: %s", id.ticket)
		}
		if visiting[id] {
			if id.stage.Stage != "" {
				return fmt.Errorf("stage acceptance dependency cycle at %s", id.stage.Stage)
			}
			return fmt.Errorf("implementation dependency cycle at %s", id.ticket)
		}
		visiting[id] = true
		for _, dep := range deps {
			if err := check(dep, forward); err != nil {
				return err
			}
		}
		done[id] = true
		return nil
	}
	for _, id := range roots {
		if err := check(id, false); err != nil {
			return err
		}
	}
	if prepared != "" {
		return check(waitNode{ticket: prepared}, true)
	}
	return nil
}
