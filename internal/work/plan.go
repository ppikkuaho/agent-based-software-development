package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gui2/internal/project"
)

// Requires names implementation tickets, not capabilities or preferences in
// the suggested sequence. The designer's stage prerequisites remain separate.
type PlannedTicket struct {
	Ticket, Stage, Title, Description, Size string
	// Lines that come plus lines that go, without tests. Nil if not estimated.
	ExpectedLines *uint  `json:",omitempty"`
	Kind          string `json:",omitempty"` // one of kinds, or empty
	Sensitive     *bool  `json:",omitempty"` // to the quality of the work; nil if not known
	// Also covers the other named stages of this design with the same
	// implementation. Each stage retains its own acceptance criteria.
	Also     []string `json:",omitempty"`
	Requires []string `json:",omitempty"`
}

type ImplementationPlan struct {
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
CREATE TEMP VIEW IF NOT EXISTS current_plans AS SELECT p.* FROM plans p
 WHERE NOT EXISTS (SELECT 1 FROM plans n WHERE n.previous=p.revision AND n.job=p.job);
-- current_plans keeps the final revision of each job for recovery. A design
-- correction creates a different job under the same design release. Only
-- retire the older graph once a later assignment has recorded its plan.
CREATE TEMP VIEW IF NOT EXISTS effective_plans AS
 SELECT p.*,r.source FROM current_plans p JOIN planner_assignments a USING(job)
 JOIN planning_reviews r ON a.release=r.ref
 WHERE NOT EXISTS (SELECT 1 FROM planner_assignments n JOIN planning_reviews nr ON nr.ref=n.release
 JOIN current_plans np ON np.job=n.job WHERE nr.source=r.source AND n.rowid>a.rowid);
CREATE TABLE IF NOT EXISTS ticket_continuity (
 revision TEXT NOT NULL, ticket TEXT NOT NULL, basis TEXT NOT NULL,
 PRIMARY KEY(revision,ticket), FOREIGN KEY(revision,ticket) REFERENCES plan_tickets(revision,ticket),
 FOREIGN KEY(basis,ticket) REFERENCES plan_tickets(revision,ticket)
);
CREATE TEMP VIEW IF NOT EXISTS ticket_versions AS SELECT t.revision,t.ticket,coalesce(c.basis,t.revision) AS basis
 FROM plan_tickets t LEFT JOIN ticket_continuity c USING(revision,ticket);
CREATE TABLE IF NOT EXISTS plan_waits (
 plan TEXT NOT NULL REFERENCES plans(revision), ticket TEXT NOT NULL,
 stage TEXT NOT NULL, output TEXT NOT NULL, prerequisites TEXT NOT NULL,
 PRIMARY KEY(plan,ticket,stage)
);
-- What an order pinned about its own ticket can still hold in the current
-- plan of the same job, whatever else that plan has changed. The ticket keeps
-- its basis.
CREATE TEMP VIEW IF NOT EXISTS order_plans AS
 SELECT old.revision AS pinned,v.ticket,cur.revision AS current FROM ticket_versions v JOIN plans old USING(revision)
 JOIN effective_plans cur USING(job) JOIN ticket_versions n ON n.revision=cur.revision AND n.ticket=v.ticket AND n.basis=v.basis;`

func plannerFor(q queryer, actor project.Session, request PlanningRequest) error {
	var ok bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_assignments a
 JOIN planning_reviews r ON a.release=r.ref JOIN initial_launches l ON l.job=a.planner
 WHERE l.home=? AND l.session=? AND a.job=? AND r.output=?
)`, actor.Home, actor.ID, request.Job, request.Output).Scan(&ok)
	if err == nil && !ok {
		return ErrAuthority
	}
	return err
}

func (p ImplementationPlan) validate(design FunctionalDesign) error {
	if len(p.Tickets) == 0 {
		return errors.New("a plan needs at least one ticket")
	}
	known := make(map[string]bool)
	for _, stage := range design.Stages {
		known[stage.Stage] = true
	}
	seen := make(map[string]bool)
	for _, t := range p.Tickets {
		if !completeRefs(t.Ticket, t.Stage, t.Title, t.Description, t.Size) || seen[t.Ticket] {
			return errors.New("distinct, complete planned tickets required")
		}
		if err := checkKind(t.Kind); err != nil {
			return err
		}
		seen[t.Ticket] = true
		stages := map[string]bool{}
		for _, stage := range append([]string{t.Stage}, t.Also...) {
			if !known[stage] || stages[stage] {
				return fmt.Errorf("unknown or repeated stage: %s", stage)
			}
			stages[stage] = true
		}
		for _, dep := range t.Requires {
			if !completeRefs(dep) || dep == t.Ticket {
				return fmt.Errorf("invalid ticket prerequisite for %s", t.Ticket)
			}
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
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_assignments a JOIN initial_launches l ON l.job=a.planner
 WHERE l.home=? AND l.session=? AND a.job=?)`, actor.Home, actor.ID, p.Job).Scan(&assigned); err != nil {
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
	unchanged, err := s.unchangedTickets(p)
	if err != nil {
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
		// A first result may already be in flight. A later one cannot change the
		// plan of a design that is held or returned.
		if current != "" {
			if err := checkCurrentPlanning(tx, p.PlanningRequest); err != nil {
				return err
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
    WHERE t.ticket=? AND (r.source<>? OR t.stage<>?)) OR EXISTS(SELECT 1 FROM tickets t WHERE t.ticket=? AND NOT EXISTS(SELECT 1 FROM normal_claims n WHERE n.ticket=t.ticket))
    OR EXISTS(SELECT 1 FROM `+orderedStillPlanned+` JOIN ticket_details d ON d.rowid=position WHERE d.ticket=? AND d.revision IN `+orderedUndesigned+`)`,
				item.Ticket, source, item.Stage, item.Ticket, item.Ticket).Scan(&conflict)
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
		for _, ticket := range unchanged {
			if _, err = tx.Exec(`INSERT INTO ticket_continuity(revision,ticket,basis)
 SELECT ?,ticket,basis FROM ticket_versions WHERE revision=? AND ticket=?`, ref, p.Previous, ticket); err != nil {
				return err
			}
		}
		if err = indexPlanWaits(tx, ref, p, d); err != nil {
			return err
		}
		if err = preserveClaims(tx, p); err != nil {
			return err
		}
		return requiredArePlanned(tx)
	})
	if err != nil {
		return PlanReceipt{}, err
	}
	return receipt, nil
}

// requiredArePlanned refuses a plan that names a ticket that no current plan
// has, or that leaves out one which another plan needs.
func requiredArePlanned(tx *sql.Tx) error {
	missing, err := strs(tx, `WITH planned AS (SELECT ticket,requires FROM plan_tickets JOIN effective_plans USING(revision))
 SELECT DISTINCT value FROM planned JOIN json_each(requires) WHERE value NOT IN (SELECT ticket FROM planned)`)
	if err == nil && len(missing) != 0 {
		err = fmt.Errorf("unknown planned prerequisite: %s", strings.Join(missing, ", "))
	}
	return err
}

// A change elsewhere in a plan must not invalidate an unchanged ticket.
// Compare adjacent snapshots, so removing and later restoring a ticket
// does not revive earlier links. Read the prior document outside the tx.
func (s *Store) unchangedTickets(p ImplementationPlan) ([]string, error) {
	if p.Previous == "" {
		return nil, nil
	}
	raw, err := s.project.Revision(p.Previous)
	if err != nil {
		return nil, err
	}
	var old ImplementationPlan
	if err = json.Unmarshal([]byte(raw), &old); err != nil {
		return nil, err
	}
	if old.Job != p.Job {
		return nil, ErrStale
	}
	prior := map[string]PlannedTicket{}
	for _, item := range old.Tickets {
		prior[item.Ticket] = item
	}
	var ids []string
	for _, item := range p.Tickets {
		prev := prior[item.Ticket]
		if prev.Stage == item.Stage && prev.Title == item.Title && prev.Description == item.Description && prev.Size == item.Size && prev.Kind == item.Kind && reflect.DeepEqual(prev.ExpectedLines, item.ExpectedLines) && reflect.DeepEqual(prev.Sensitive, item.Sensitive) && slices.Equal(prev.Also, item.Also) && slices.Equal(prev.Requires, item.Requires) {
			ids = append(ids, item.Ticket)
		}
	}
	return ids, nil
}

// indexPlanWaits records which stages each ticket covers, and what those need of
// other designs. What they need of their own the order says.
func indexPlanWaits(tx *sql.Tx, ref string, p ImplementationPlan, d FunctionalDesign) error {
	needs := map[string]string{}
	for _, stage := range d.Stages {
		data, err := json.Marshal(slices.DeleteFunc(slices.Clone(stage.Requires), func(name string) bool {
			return slices.ContainsFunc(d.Stages, func(s FunctionalStage) bool { return s.Stage == name })
		}))
		if err != nil {
			return err
		}
		needs[stage.Stage] = string(data)
	}
	for _, ticket := range p.Tickets {
		for _, stage := range append([]string{ticket.Stage}, ticket.Also...) {
			if _, err := tx.Exec(`INSERT INTO plan_waits(plan,ticket,stage,output,prerequisites) VALUES(?,?,?,?,?)`, ref, ticket.Ticket, stage, p.Output, needs[stage]); err != nil {
				return err
			}
		}
	}
	return nil
}
