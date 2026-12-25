package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gui2/internal/project"
)

// A planner supplies just the additional information. The ticket, stage
// criteria and dependencies come from checked plans and reviewed designs.
type TicketDetail struct {
	Ticket, Goal, Boundaries, Sources, Verification string
	Plans                                           []string
	Previous                                        string     `json:",omitempty"`
	RequiresStages                                  []StageRef `json:",omitempty"`
	RequiresTickets                                 []string   `json:",omitempty"` // besides those of the plan, with or without a design
	Effort                                          string     `json:",omitempty"`
	Model                                           string     `json:",omitempty"`
	Files                                           []string   `json:",omitempty"` // what the implementer has in full from the start
	// Instead of plans, for a ticket without a design.
	Title, Reason, Acceptance string `json:",omitempty"`
	ExpectedLines             *uint  `json:",omitempty"`
	Kind                      string `json:",omitempty"`
	Sensitive                 *bool  `json:",omitempty"`
	FromTicket                string `json:",omitempty"` // the ticket it corrects, if any
}

type OrderStage struct {
	StageRef
	Plan, Architecture, Criteria string
	Requires                     []string `json:",omitempty"`
}

type OrderBasis struct {
	Description string
	Coverage    []OrderStage
}

type DetailReceipt struct{ Ticket, Revision, Previous, Recorded string }

const detailSchema = `
CREATE TABLE IF NOT EXISTS ticket_details (
 revision TEXT PRIMARY KEY NOT NULL, ticket TEXT NOT NULL, previous TEXT NOT NULL,
 request TEXT UNIQUE NOT NULL, recorded TEXT NOT NULL,
 author_home TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', -- empty if a build before this recorded it. That build cannot read a column session here.
 UNIQUE(ticket,previous)
);
CREATE TABLE IF NOT EXISTS orders_taken_back (
 revision TEXT PRIMARY KEY NOT NULL REFERENCES ticket_details(revision),
 home TEXT NOT NULL, session TEXT NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL
);
-- Tickets that have not started and whose latest order was taken back. A new version puts one in line again.
CREATE TEMP VIEW IF NOT EXISTS taken_back AS SELECT ticket FROM ticket_details d JOIN orders_taken_back USING(revision)
 WHERE d.rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets);`

func detailReceipt(q queryer, request string) (DetailReceipt, error) {
	var r DetailReceipt
	var back bool
	var latest string
	err := q.QueryRow(`SELECT ticket,revision,previous,recorded,ticket IN (SELECT ticket FROM taken_back),
 (SELECT revision FROM ticket_details WHERE ticket=d.ticket ORDER BY rowid DESC LIMIT 1) FROM ticket_details d WHERE request=?`, request).Scan(&r.Ticket, &r.Revision, &r.Previous, &r.Recorded, &back, &latest)
	if err == nil && back {
		return DetailReceipt{}, fmt.Errorf("the order of ticket %s was taken back; to put it in line again, record it with Previous %s", r.Ticket, latest)
	}
	return r, err
}

// Ordered is what the planner gave for this version of an order, for the next
// one. Its plans are left out, as they may have been replaced, and what only an
// order without a design has, once a plan has the ticket.
func (s *Store) Ordered(revision string) (TicketDetail, error) {
	d, err := s.requested(`revision=?`, revision)
	if err == nil && len(d.Plans) == 0 {
		var plans []string
		if plans, err = plansInForce(s.db, d.Ticket); len(plans) != 0 {
			d.Title, d.Reason, d.Acceptance, d.FromTicket, d.Kind, d.ExpectedLines, d.Sensitive = "", "", "", "", "", nil, nil
		}
	}
	d.Plans = nil
	return d, err
}

func (s *Store) requested(where string, args ...any) (d TicketDetail, err error) {
	var request string
	if err = s.db.QueryRow(`SELECT request FROM ticket_details WHERE `+where, args...).Scan(&request); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = fmt.Errorf("%w: Previous names no order", ErrStale)
		}
		return d, err
	}
	text, err := s.project.Revision(request)
	if err == nil {
		err = json.Unmarshal([]byte(text), &d)
	}
	return d, err
}

// orderer refuses everybody but the attached planner of this ticket.
func orderer(q queryer, actor project.Session, ticket string) error {
	var job string
	var ok bool
	err := q.QueryRow(`SELECT job,EXISTS(SELECT 1 FROM initial_launches l WHERE l.job=p.job AND home=? AND session=?) FROM (SELECT `+plannerOf("?")+` AS job) p`, actor.Home, actor.ID, ticket).Scan(&job, &ok)
	if err == nil && !ok {
		err = fmt.Errorf("%w: ticket %s is planned by %s", ErrAuthority, ticket, job)
	}
	return err
}

// orders says who may record or take back an order: its planner, and one without
// a design also the architect, but none that would replace one with Plans. The
// review of such a ticket needs an architecture, so the architect offers one first.
func (s *Store) orders(q queryer, actor project.Session, ticket string, direct bool) error {
	err := orderer(q, actor, ticket)
	if !errors.Is(err, ErrAuthority) || !direct {
		return err
	}
	e, failed := entry(q, s.project.Manager)
	if failed != nil {
		return failed
	}
	if e == nil {
		return err
	}
	if failed = architect(q, s.project.Manager, actor, e.ArchitectureJob); errors.Is(failed, ErrAuthority) {
		return err // It names who may.
	} else if failed != nil {
		return failed
	}
	var planned, offered bool
	err = q.QueryRow(`SELECT coalesce((SELECT revision NOT IN `+orderedUndesigned+` FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1),0),
 EXISTS(SELECT 1 FROM architecture_offers)`, ticket).Scan(&planned, &offered)
	switch {
	case err != nil:
		return err
	case planned:
		return fmt.Errorf("%w: ticket %s has an order with Plans, which is the planner's", ErrAuthority, ticket)
	case !offered:
		return errors.New("offer an architecture first; the review of a ticket without a design needs it")
	}
	return nil
}

// Detail commits no start and grants no allowance. Reconcile a lost reply
// even after a later plan or release has replaced its original inputs.
func (s *Store) Detail(actor project.Session, d TicketDetail) (DetailReceipt, error) {
	if err := s.orders(s.db, actor, d.Ticket, len(d.Plans) == 0); err != nil {
		if errors.Is(err, ErrAuthority) && d.Title+d.Reason+d.Acceptance == "" {
			if plans, failed := plansInForce(s.db, d.Ticket); failed == nil && len(plans) == 0 {
				err = fmt.Errorf("%w: no plan in force has ticket %s", ErrAuthority, d.Ticket)
			}
		}
		return DetailReceipt{}, err
	}
	if !completeRefs(d.Ticket, d.Goal, d.Boundaries, d.Sources, d.Verification) {
		return DetailReceipt{}, errors.New("ticket, goal, boundaries, relevant sources and verification required")
	}
	_, model := s.CheckModel(d.Model, d.Effort, false)
	if err := errors.Join(checkEffort(d.Effort), model, checkKind(d.Kind), checkFiles(d.Files)); err != nil {
		return DetailReceipt{}, err
	}
	if len(d.Plans) == 0 && d.Title+d.Reason+d.Acceptance == "" {
		// A repeat has the plans of the first time, also after a later plan.
		old, err := s.requested(`ticket=? AND previous=?`, d.Ticket, d.Previous)
		if d.Plans = old.Plans; errors.Is(err, ErrStale) {
			d.Plans, err = plansInForce(s.db, d.Ticket)
		}
		if err != nil {
			return DetailReceipt{}, err
		}
		if len(d.Plans) == 0 && d.Previous == "" {
			// The first order may have been one without a design.
			if plans, err := plansInForce(s.db, d.Ticket); err != nil {
				return DetailReceipt{}, err
			} else if len(plans) != 0 {
				return DetailReceipt{}, fmt.Errorf("ticket %s has an order already; give its revision as Previous. gui2 plan orders WORKSPACE shows it.", d.Ticket)
			}
		}
		if len(d.Plans) == 0 {
			return DetailReceipt{}, fmt.Errorf("no plan in force has ticket %s; without a design it takes Title, Reason and Acceptance", d.Ticket)
		}
	}
	d.Plans = slices.Sorted(slices.Values(d.Plans))
	data, err := json.Marshal(d)
	if err != nil {
		return DetailReceipt{}, err
	}
	request, err := s.project.Retain(string(data))
	if err != nil {
		return DetailReceipt{}, err
	}
	if old, err := detailReceipt(s.db, request); !errors.Is(err, sql.ErrNoRows) {
		return old, err
	}
	order, inputs, err := s.buildOrder(d)
	if err != nil {
		return DetailReceipt{}, err
	}
	data, err = json.Marshal(struct {
		Order
		Previous string `json:",omitempty"`
	}{order, d.Previous})
	if err != nil {
		return DetailReceipt{}, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return DetailReceipt{}, err
	}
	var receipt DetailReceipt
	err = s.change(func(tx *sql.Tx) error {
		old, err := detailReceipt(tx, request)
		if err == nil {
			receipt = old
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = checkOrderInputs(tx, actor, d.Ticket, d.Plans, inputs); err != nil {
			return err
		}
		if err = checkFromTicket(tx, d.FromTicket, StageRef{}); err != nil {
			return err
		}
		if err = checkRequired(tx, d.Ticket, d.RequiresTickets); err != nil {
			return err
		}
		var current string
		err = tx.QueryRow(`SELECT revision FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1`, d.Ticket).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var started bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=?)`, d.Ticket).Scan(&started); err != nil {
			return err
		}
		if started {
			if gone, err := isWithdrawn(tx, d.Ticket); err != nil || !gone {
				return errors.Join(ErrOwned, err)
			}
			return fmt.Errorf("ticket %s was withdrawn; record the plan without it, and what is still needed under a new name", d.Ticket)
		}
		if d.Previous != current {
			return ErrStale
		}
		receipt = DetailReceipt{d.Ticket, ref, d.Previous, now()}
		_, err = tx.Exec(`INSERT INTO ticket_details(revision,ticket,previous,request,recorded,author_home,author) VALUES(?,?,?,?,?,?,?)`, ref, d.Ticket, d.Previous, request, receipt.Recorded, actor.Home, actor.ID)
		if err != nil {
			return err
		}
		if err = indexDetailWaits(tx, ref, d); err != nil {
			return err
		}
		return planDependencies(tx)
	})
	if err != nil {
		return DetailReceipt{}, err
	}
	return receipt, nil
}

// TakeBack keeps the latest order of a ticket from starting. The name stays
// free for a new version. A correction is decided anew instead.
func (s *Store) TakeBack(actor project.Session, e Ended) error {
	if !completeRefs(e.Ticket, e.Reason) {
		return errors.New("the ticket and the reason required")
	}
	return s.change(func(tx *sql.Tx) error {
		// Its author still can when the plan has left the ticket out, which then has no planner.
		var author bool
		if err := tx.QueryRow(`SELECT coalesce((SELECT author_home=? AND author=? FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1),0)`, actor.Home, actor.ID, e.Ticket).Scan(&author); err != nil {
			return err
		}
		if !author {
			if err := s.orders(tx, actor, e.Ticket, true); err != nil && s.deliveryActor(tx, actor) != nil {
				return err
			}
		}
		var refusal string
		err := tx.QueryRow(`SELECT CASE WHEN ?1 IN (SELECT ticket FROM tickets WHERE completed IS NOT NULL) THEN 'is merged'
 WHEN ?1 IN (SELECT ticket FROM withdrawn) THEN 'was withdrawn'
 WHEN ?1 IN (SELECT ticket FROM finding_fixes) AND ?1 NOT IN (SELECT ticket FROM attempts) THEN 'corrects a finding; a new decision on the finding stops it'
 WHEN ?1 IN (SELECT ticket FROM tickets) THEN 'has started; gui2 plan withdraw ends it, gui2 plan reassign gives it to another implementer'
 WHEN ?1 IN (SELECT ticket FROM taken_back) THEN 'has no order in line; the last one was taken back'
 WHEN ?1 NOT IN (SELECT ticket FROM ticket_details) THEN 'has no order' ELSE '' END`, e.Ticket).Scan(&refusal)
		if err == nil && refusal != "" {
			err = fmt.Errorf("ticket %s %s", e.Ticket, refusal)
		}
		if err == nil {
			_, err = tx.Exec(`INSERT INTO orders_taken_back(revision,home,session,reason,recorded)
 SELECT revision,?,?,?,? FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1`, actor.Home, actor.ID, e.Reason, now(), e.Ticket)
		}
		return err
	})
}

// checkRequired refuses a name that would keep an order waiting for nothing.
func checkRequired(tx *sql.Tx, own string, tickets []string) error {
	for _, ticket := range tickets {
		var refusal string
		err := tx.QueryRow(`SELECT CASE WHEN ?1=?2 THEN 'is the ticket of this order'
 WHEN ?1 IN (SELECT ticket FROM withdrawn) THEN 'was withdrawn'
 WHEN ?1 IN `+superseded+` THEN 'is a correction that a new decision stopped'
 WHEN ?1 IN (SELECT ticket FROM taken_back) THEN 'has no order in line; the last one was taken back'
 WHEN ?1 NOT IN (SELECT ticket FROM tickets UNION SELECT ticket FROM ticket_details) THEN 'has no order'
 WHEN ?1 NOT IN (SELECT ticket FROM tickets UNION SELECT ticket FROM `+orderedStillPlanned+`) THEN 'is in no current plan' ELSE '' END`, ticket, own).Scan(&refusal)
		if err != nil {
			return err
		}
		if refusal != "" {
			return fmt.Errorf("RequiresTickets: ticket %q %s", ticket, refusal)
		}
	}
	return nil
}

// addNames leaves the list of the plan as it is and adds each new name once.
func addNames(names, more []string) []string {
	names = slices.Clone(names)
	for _, name := range more {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func (s *Store) buildOrder(d TicketDetail) (Order, []PlanningRequest, error) {
	o := Order{Effort: d.Effort, Model: d.Model, Files: d.Files, Ticket: d.Ticket, Goal: d.Goal, Boundaries: d.Boundaries, Sources: d.Sources, Verification: d.Verification, Planned: &OrderBasis{}}
	if len(d.Plans) == 0 || d.Title+d.Reason+d.Acceptance+d.FromTicket+d.Kind != "" || d.ExpectedLines != nil || d.Sensitive != nil {
		return s.directOrder(o, d)
	}
	var inputs []PlanningRequest
	var criteria []string
	covered := map[string]string{}
	required := map[string]string{}
	for _, ref := range d.Plans {
		text, err := s.project.Revision(ref)
		if err != nil {
			return Order{}, nil, err
		}
		var plan ImplementationPlan
		if err = json.Unmarshal([]byte(text), &plan); err != nil {
			return Order{}, nil, err
		}
		input, err := s.PlannerInput(plan.PlanningRequest)
		if err != nil {
			return Order{}, nil, err
		}
		inputs = append(inputs, plan.PlanningRequest)
		var names []string
		for _, t := range plan.Tickets {
			if t.Ticket == d.Ticket {
				if o.Stage != "" {
					return Order{}, nil, ErrChanged
				}
				o.Stage, o.Revision, o.Title, o.Size, o.ExpectedLines, o.Kind, o.Sensitive, o.Requires = t.Stage, plan.Output, t.Title, t.Size, t.ExpectedLines, t.Kind, t.Sensitive, addNames(t.Requires, d.RequiresTickets)
				o.Planned.Description = t.Description
				names = append([]string{t.Stage}, t.Also...)
			}
		}
		for _, link := range plan.Shared {
			if link.Ticket == d.Ticket {
				names = append(names, link.Stage)
			}
		}
		for _, name := range names {
			if covered[name] != "" {
				return Order{}, nil, fmt.Errorf("ambiguous stage: %s", name)
			}
			i := slices.IndexFunc(input.Functional.Stages, func(stage FunctionalStage) bool { return stage.Stage == name })
			if i < 0 {
				return Order{}, nil, ErrStale
			}
			stage := input.Functional.Stages[i]
			covered[name] = plan.Output
			criteria = append(criteria, name+": "+stage.Criteria)
			o.Planned.Coverage = append(o.Planned.Coverage, OrderStage{StageRef{name, plan.Output}, ref, input.Source.ReviewedRevision, stage.Criteria, stage.Requires})
			for _, dep := range stage.Requires {
				// A prerequisite defined in this same design already has a
				// revision. It cannot be rebound to a namesake in another design.
				bound := required[dep]
				if slices.ContainsFunc(input.Functional.Stages, func(s FunctionalStage) bool { return s.Stage == dep }) {
					if bound != "" && bound != plan.Output {
						return Order{}, nil, ErrDependency
					}
					bound = plan.Output
				}
				required[dep] = bound
			}
		}
	}
	if o.Stage == "" {
		return Order{}, nil, ErrStale
	}
	o.Acceptance = strings.Join(criteria, "\n")
	// Keep internal dependencies on the stage for assessment, but do not
	// wait on acceptance of the very ticket that supplies that capability.
	for name, version := range covered {
		if bound := required[name]; bound != "" && bound != version {
			return Order{}, nil, ErrDependency
		}
		delete(required, name)
	}
	for _, dep := range d.RequiresStages {
		if bound, needed := required[dep.Stage]; !needed || !completeRefs(dep.Revision) || (bound != "" && dep.Revision != bound) {
			return Order{}, nil, ErrDependency
		}
		if required[dep.Stage] != "" {
			delete(required, dep.Stage)
			o.RequiresStages = append(o.RequiresStages, dep)
			continue
		}
		// An accepted stage can be built on, whatever becomes of its design.
		accepted, err := acceptance(s.db, StageRef{stageKey(dep), dep.Revision})
		if err != nil {
			return Order{}, nil, err
		}
		if accepted != nil {
			delete(required, dep.Stage)
			o.RequiresStages = append(o.RequiresStages, dep)
			continue
		}
		r, err := latestPlanning(s.db, dep.Revision)
		if err != nil {
			return Order{}, nil, err
		}
		if r != nil && r.Decision == "return" {
			return Order{}, nil, ErrStale // Its replacement has another revision.
		}
		if r == nil || r.Decision != "release" {
			return Order{}, nil, unmet{NeedsDesign, dep.Stage, "the design of stage " + dep.Stage + " is not released"}
		}
		req := PlanningRequest{Job: r.Assignment, Output: r.Revision, Release: r.Ref}
		source, err := s.PlannerInput(req)
		if err != nil {
			return Order{}, nil, err
		}
		if !slices.ContainsFunc(source.Functional.Stages, func(stage FunctionalStage) bool { return stage.Stage == dep.Stage }) {
			return Order{}, nil, ErrDependency
		}
		inputs = append(inputs, req)
		delete(required, dep.Stage)
		o.RequiresStages = append(o.RequiresStages, dep)
	}
	// A prerequisite from the same design already has an exact revision.
	// Keep the order reproducible and preserve any explicit historical order.
	var inferred []string
	for name, revision := range required {
		if revision == "" {
			return Order{}, nil, ErrDependency
		}
		inferred = append(inferred, name)
	}
	slices.Sort(inferred)
	for _, name := range inferred {
		o.RequiresStages = append(o.RequiresStages, StageRef{name, required[name]})
	}
	return o, inputs, nil
}

// The current membership is derived from both ownership and sharing. No
// supplied subset can silently omit the criteria of a second capability.
func checkOrderInputs(tx *sql.Tx, actor project.Session, ticket string, plans []string, inputs []PlanningRequest) error {
	refs, err := plansInForce(tx, ticket)
	if err != nil {
		return err
	}
	if !slices.Equal(refs, plans) {
		return ErrStale
	}
	if len(plans) != 0 {
		if err = orderer(tx, actor, ticket); err != nil {
			return err
		}
	}
	for _, req := range inputs {
		if err = checkCurrentPlanning(tx, req); err != nil {
			return err
		}
	}
	return nil
}

// plansInForce has the plans that have the ticket or borrow it.
func plansInForce(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, ticket string) ([]string, error) {
	rows, err := q.Query(`SELECT t.revision,1 FROM plan_tickets t JOIN effective_plans USING(revision) WHERE t.ticket=?
 UNION SELECT s.revision,linked.basis=cur.basis FROM shared_coverage s JOIN effective_plans b ON b.revision=s.revision
 JOIN ticket_versions linked ON linked.revision=s.owner_plan AND linked.ticket=s.ticket
 JOIN ticket_versions cur ON cur.ticket=s.ticket JOIN effective_plans a ON a.revision=cur.revision
 WHERE s.ticket=? ORDER BY 1`, ticket, ticket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []string
	for rows.Next() {
		var ref string
		var same bool
		if err = rows.Scan(&ref, &same); err != nil {
			return nil, err
		}
		if !same {
			return nil, ErrStale
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func details(tx *sql.Tx) ([]DetailReceipt, error) {
	rows, err := tx.Query(`SELECT d.ticket,d.revision,d.previous,d.recorded FROM ticket_details d
 WHERE NOT EXISTS(SELECT 1 FROM ticket_details n WHERE n.ticket=d.ticket AND n.previous=d.revision) ORDER BY d.ticket`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []DetailReceipt
	for rows.Next() {
		var r DetailReceipt
		if err = rows.Scan(&r.Ticket, &r.Revision, &r.Previous, &r.Recorded); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}
