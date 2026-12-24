package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gui2/internal/project"
)

// How the project stands: its design assignments, their stages and what is
// open in them. Names and titles are for people. Revisions are there to ask
// further, not to be shown.

// Where a design assignment of the current architecture is.
const (
	Undecided      = "undecided" // the manager has not decided about it
	Held           = "held"
	Returned       = "returned" // to the architect
	WaitsDesigner  = "waits for a designer"
	BeingDesigned  = "being designed"
	Designed       = "designed" // handed in, and the manager has not decided
	DesignHeld     = "design held"
	DesignReturned = "design returned"
	BeingPlanned   = "being planned" // released, and the planner owes a plan
	Planned        = "planned"
	Replaced       = "replaced" // no longer in the architecture, and something of it is open
)

type AssignmentProgress struct {
	Name, State, Since string
	Stages             []StageProgress
}

// Where a stage is. Planned, above, is the first of these states.
const (
	InWork = "in work"
	Ripe   = "ready to be judged" // judgeable, in roles.go, says when
	// Accepted, in roles.go: accepted, and something is still open.
	Closed = "closed"
)

type StageProgress struct {
	StageRef
	State           string
	Merged, Tickets int      // of the planned tickets; corrections are not counted
	Accepted        string   // when
	After           []string // the stages it needs that keep its orders waiting
	Replaced        bool     // its design is no longer the current one
	// Open is what keeps the stage from being closed. A closed stage has none.
	Open []OpenMatter
}

const (
	OpenAcceptance = "acceptance"
	OpenReview     = "review"  // Name is FunctionalQA or CodeReview
	OpenFinding    = "finding" // Name is its condition
	OpenTicket     = "ticket"  // Name is its title
)

type OpenMatter struct {
	Kind, Name string
	Started    bool // a review or a ticket
}

// Progress follows the current architecture. A stage of a replaced design is
// there only while something of it is open.
func (s *Store) Progress() ([]AssignmentProgress, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	found, err := s.assignments(tx)
	if err != nil {
		return nil, err
	}
	reviews, findings, err := s.reviewed(tx)
	if err != nil {
		return nil, err
	}
	var result []AssignmentProgress
	current := map[StageRef]bool{}
	met := map[string]bool{}
	for _, a := range found {
		if a.plan {
			d, err := s.functional(a.output)
			if err != nil {
				return nil, err
			}
			for _, stage := range d.Stages {
				ref := StageRef{stage.Stage, a.output}
				p, err := s.stageProgress(tx, ref, reviews, findings)
				if err != nil {
					return nil, err
				}
				p.After = stage.Requires
				current[ref] = true
				missing := stageOnMain(tx, ref)
				if missing != nil && !Refused(missing) {
					return nil, missing
				}
				met[ref.Stage] = met[ref.Stage] || missing == nil
				a.Stages = append(a.Stages, p)
			}
		}
		result = append(result, a.AssignmentProgress)
	}
	for _, a := range result {
		for i, p := range a.Stages {
			a.Stages[i].After = slices.DeleteFunc(slices.Clone(p.After), func(name string) bool { return met[name] })
		}
	}
	old, err := list(tx, func(r *sql.Rows, ref *StageRef) error { return r.Scan(&ref.Stage, &ref.Revision) },
		`SELECT stage,revision FROM normal_coverage WHERE revision NOT IN `+undesigned+` GROUP BY stage,revision ORDER BY min(rowid)`)
	if err != nil {
		return nil, err
	}
	for _, ref := range old {
		if current[ref] {
			continue
		}
		p, err := s.stageProgress(tx, ref, reviews, findings)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(p.Open, func(o OpenMatter) bool {
			return o.Kind == OpenReview || o.Kind == OpenFinding || o.Kind == OpenTicket && o.Started
		}) {
			continue
		}
		p.Replaced = true
		name, err := designName(tx, ref.Revision)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(result, func(a AssignmentProgress) bool { return a.Name == name })
		if i < 0 {
			i = len(result)
			result = append(result, AssignmentProgress{Name: name, State: Replaced})
		}
		result[i].Stages = append(result[i].Stages, p)
	}
	return result, nil
}

// StageProgress says how one stage stands, also one of a replaced design. This
// is the one rule for a closed stage: it is accepted, every review of it has
// reported, every finding has a decision that ends it, and no ticket is open.
func (s *Store) StageProgress(ref StageRef) (StageProgress, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return StageProgress{}, err
	}
	defer tx.Rollback()
	reviews, findings, err := s.reviewed(tx)
	if err != nil {
		return StageProgress{}, err
	}
	p, err := s.stageProgress(tx, ref, reviews, findings)
	if err == nil && p.Tickets == 0 {
		err = ErrStale
	}
	return p, err
}

// Done is work of a closed stage, or of a finished ticket without a design,
// that had a worktree of its own: the Root of an implementer, also of one whose
// ticket was taken, a start of the review Job with its Evidence, or Job's
// recheck of a Decision.
type Done struct {
	Root, Job, Evidence, Decision string
	Implementer                   project.Session // the one of Root
}

// Done lists it also for replaced designs. A ticket of two stages is there with
// the first that is closed.
func (s *Store) Done() ([]Done, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	reviews, findings, err := s.reviewed(tx)
	if err != nil {
		return nil, err
	}
	type stage struct {
		StageRef
		direct bool
	}
	stages, err := list(tx, func(r *sql.Rows, x *stage) error { return r.Scan(&x.Stage, &x.Revision, &x.direct) },
		`SELECT DISTINCT stage,revision,revision IN `+undesigned+` FROM normal_coverage`)
	if err != nil {
		return nil, err
	}
	var result []Done
	add := func(query string, args ...any) error {
		found, err := list(tx, func(r *sql.Rows, d *Done) error {
			return r.Scan(&d.Root, &d.Job, &d.Evidence, &d.Decision, &d.Implementer.Home, &d.Implementer.ID)
		}, query, args...)
		result = append(result, found...)
		return err
	}
	for _, x := range stages {
		ref := x.StageRef
		p, err := s.stageProgress(tx, ref, reviews, findings)
		if err != nil {
			return nil, err
		}
		if p.State != Closed && !(x.direct && p.finishedDirect()) {
			continue
		}
		if err = add(`SELECT DISTINCT root,'','','',home,session FROM targets WHERE ticket IN (SELECT ticket FROM normal_coverage WHERE stage=? AND revision=?
 UNION SELECT f.ticket FROM finding_fixes f JOIN tickets USING(ticket) WHERE stage=?)`, ref.Stage, ref.Revision, stageKey(ref)); err != nil {
			return nil, err
		}
		for _, r := range reviews {
			if r.StageRef != ref {
				continue
			}
			if err = add(`SELECT '',job,evidence,'','','' FROM initial_launches WHERE job=?1
 UNION ALL SELECT '',r.job,'',f.decision,'','' FROM finding_fixes f JOIN finding_decisions d ON d.revision=f.decision JOIN review_reports r ON r.revision=d.report WHERE r.job=?1`, r.Job); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

// superseded are corrections whose decision was replaced before they started.
// They never start, so nobody waits for them.
const superseded = `(SELECT f.ticket FROM finding_fixes f JOIN finding_decisions d ON d.previous=f.decision
 WHERE f.ticket NOT IN (SELECT ticket FROM attempts))`

func (s *Store) stageProgress(tx *sql.Tx, ref StageRef, reviews []ReviewStatus, findings []FindingProgress) (StageProgress, error) {
	p := StageProgress{StageRef: ref}
	a, err := acceptance(tx, StageRef{stageKey(ref), ref.Revision})
	if err != nil {
		return p, err
	}
	if a != nil {
		p.Accepted = a.Accepted
	} else {
		p.Open = append(p.Open, OpenMatter{Kind: OpenAcceptance})
	}
	type member struct {
		id                                   string
		planned, fix, done, started, dropped bool
	}
	members, err := list(tx, func(r *sql.Rows, m *member) error {
		return r.Scan(&m.id, &m.planned, &m.fix, &m.done, &m.started, &m.dropped)
	}, `SELECT x.ticket,max(x.planned),max(x.fix),coalesce(t.completed IS NOT NULL,0),x.ticket IN (SELECT ticket FROM attempts),x.ticket IN (SELECT ticket FROM withdrawn)
 FROM (SELECT w.ticket,1 AS planned,0 AS fix FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan WHERE w.stage=?1 AND w.output=?2
  UNION ALL SELECT ticket,0,0 FROM normal_coverage WHERE stage=?1 AND revision=?2
  UNION ALL SELECT f.ticket,0,1 FROM finding_fixes f JOIN tickets USING(ticket) WHERE stage=?3 AND f.ticket NOT IN `+superseded+`) x
 LEFT JOIN tickets t ON t.ticket=x.ticket GROUP BY x.ticket ORDER BY x.ticket`, ref.Stage, ref.Revision, stageKey(ref))
	if err != nil {
		return p, err
	}
	var started bool
	for _, m := range members {
		if m.dropped && !m.planned {
			continue // Other work took its place.
		}
		if !m.fix {
			p.Tickets++
		}
		switch {
		case m.dropped: // The plan does not know yet. The ticket itself is not open.
		case m.done:
			started = true
			if !m.fix {
				p.Merged++
			}
		default:
			started = started || m.started
			title, err := s.title(tx, m.id)
			if err != nil {
				return p, err
			}
			p.Open = append(p.Open, OpenMatter{OpenTicket, title, m.started})
		}
	}
	for _, r := range reviews {
		if r.covers(ref) && r.Report == nil {
			p.Open = append(p.Open, OpenMatter{OpenReview, r.Kind, r.Reserved != ""})
		}
	}
	for _, f := range findings {
		if f.Stage == ref {
			p.Open = append(p.Open, OpenMatter{Kind: OpenFinding, Name: f.Condition})
		}
	}
	switch {
	case len(p.Open) == 0:
		p.State = Closed
	case a != nil:
		p.State = Accepted
	case !started:
		p.State = Planned
	default:
		p.State = Ripe
		if _, err = judgeable(tx, ref); Refused(err) {
			p.State, err = InWork, nil
		}
	}
	return p, err
}

// assignment also says what the design has become.
type assignment struct {
	AssignmentProgress
	output string // its current design, once handed in and not returned
	plan   bool   // which has a plan
}

func (s *Store) assignments(tx *sql.Tx) ([]assignment, error) {
	type row struct{ name, decision, reviewed, started, finished string }
	rows, err := list(tx, func(r *sql.Rows, x *row) error {
		return r.Scan(&x.name, &x.decision, &x.reviewed, &x.started, &x.finished)
	}, `SELECT a.assignment,coalesce(r.decision,''),coalesce(r.reviewed,o.offered),coalesce((SELECT max(started) FROM design_returns WHERE review=d.review AND replacement IS NULL),d.started,''),coalesce(d.finished,'')
 FROM `+currentOffer+` o JOIN design_state a USING(revision) LEFT JOIN design_reviews r ON r.ref=a.review LEFT JOIN design_starts d ON d.review=a.designer ORDER BY a.position`)
	if err != nil {
		return nil, err
	}
	var result []assignment
	for _, x := range rows {
		a := assignment{AssignmentProgress: AssignmentProgress{Name: x.name, Since: x.reviewed}}
		switch {
		case x.decision == "":
			a.State = Undecided
		case x.decision == "hold":
			a.State = Held
		case x.decision == "return":
			a.State = Returned
		case x.started == "":
			a.State = WaitsDesigner
		case x.finished == "":
			a.State, a.Since = BeingDesigned, x.started
		default:
			if err := design(tx, &a, x.finished); err != nil {
				return nil, err
			}
		}
		result = append(result, a)
	}
	return result, nil
}

// design fills in where a design is that was handed in.
func design(tx *sql.Tx, a *assignment, finished string) error {
	var d DesignReceipt
	if err := json.Unmarshal([]byte(finished), &d); err != nil {
		return err
	}
	var decision string
	var owed bool
	a.output, a.Since = d.Output, d.Offered
	err := tx.QueryRow(`SELECT decision,reviewed,EXISTS(SELECT 1 FROM effective_plans WHERE job=?2),NOT EXISTS(SELECT 1 FROM plans WHERE job=?2)
 FROM planning_reviews WHERE output=?1 ORDER BY rowid DESC LIMIT 1`, d.Output, d.PlanningJob).Scan(&decision, &a.Since, &a.plan, &owed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch {
	case decision == "":
		a.State = Designed
	case decision == "hold":
		a.State = DesignHeld
	case decision == "return":
		a.State, a.output, a.plan = DesignReturned, "", false
	case owed:
		a.State = BeingPlanned
	default:
		a.State = Planned
	}
	return nil
}

// Where a finding is that nothing has ended.
const (
	FindingUndecided     = "finding undecided"
	FindingInvestigated  = "under investigation"
	FindingReferred      = "referred to the manager"
	CorrectionUnordered  = "correction not ordered"
	CorrectionOrdered    = "correction ordered" // Correction names the ticket, which may have started
	CorrectionUnchecked  = "correction merged, not rechecked"
	CorrectionUnresolved = "correction did not meet the condition"
	CorrectionWithdrawn  = "correction withdrawn"
)

type FindingProgress struct {
	FindingRef
	Stage            StageRef
	Review           string // FunctionalQA or CodeReview
	Condition        string
	State, Since     string
	Decider          string // Manager or Coordinator; empty while others work on it
	Correction       string `json:",omitempty"` // the title of its ticket
	CorrectionTicket string `json:",omitempty"`
}

// OpenFindings lists the findings without a decision that ends them.
func (s *Store) OpenFindings() ([]FindingProgress, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, findings, err := s.reviewed(tx)
	return findings, err
}

func (s *Store) reviewed(tx *sql.Tx) ([]ReviewStatus, []FindingProgress, error) {
	reviews, err := reviewJobs(tx)
	if err != nil {
		return nil, nil, err
	}
	var open []FindingProgress
	for _, r := range reviews {
		if r.Report == nil {
			continue
		}
		var count int
		if err = tx.QueryRow(`SELECT findings FROM review_reports WHERE job=?`, r.Job).Scan(&count); err != nil {
			return nil, nil, err
		}
		for n := range count {
			f := FindingProgress{FindingRef: FindingRef{r.Report.Revision, n + 1}, Stage: r.StageRef, Review: r.Kind, Since: r.Report.Recorded}
			if err = s.findingState(tx, &f); err != nil {
				return nil, nil, err
			}
			if f.State == "" {
				continue
			}
			_, finding, err := s.finding(f.FindingRef)
			if err != nil {
				return nil, nil, err
			}
			f.Condition = finding.Condition
			if f.CorrectionTicket != "" {
				if f.Correction, err = s.title(tx, f.CorrectionTicket); err != nil {
					return nil, nil, err
				}
			}
			open = append(open, f)
		}
	}
	return reviews, open, nil
}

// findingState leaves the state empty if the latest decision ends the finding.
func (s *Store) findingState(tx *sql.Tx, f *FindingProgress) error {
	d, err := scanDecision(tx.QueryRow(decisionsQuery+` WHERE report=? AND number=? ORDER BY rowid DESC LIMIT 1`, f.Report, f.Number))
	if errors.Is(err, sql.ErrNoRows) {
		f.State, f.Decider = FindingUndecided, Coordinator
		return nil
	}
	if err != nil {
		return err
	}
	f.Since, f.Decider = d.Recorded, Coordinator
	o, known := outcomes[d.Disposition]
	if !known {
		return fmt.Errorf("%w: %q", errOutcome, d.Disposition)
	}
	// Once referred, a finding waits for the manager, but an investigation is
	// finished by the one who wanted it. An unmet recheck that came after the
	// decision is news, whatever that decision was.
	var referred bool
	var late string
	if err = tx.QueryRow(`SELECT `+managersFinding+`,
 coalesce((SELECT recorded FROM finding_rechecks WHERE decision=?3 AND result='unresolved' AND julianday(recorded)>=julianday(?4)),'')
 FROM (SELECT ?1 AS report,?2 AS number) d`,
		f.Report, f.Number, d.Previous, d.Recorded).Scan(&referred, &late); err != nil {
		return err
	}
	if late == "" && o.state == FindingInvestigated {
		referred = d.DecidedBy == s.project.Manager.ID
	}
	if referred {
		f.Decider = Manager
	}
	if late != "" {
		f.State, f.Since = CorrectionUnresolved, late
		return nil
	}
	if f.State = o.state; f.State == untilMet {
		return correctionState(tx, f, d.Revision)
	}
	return nil
}

func correctionState(tx *sql.Tx, f *FindingProgress, decision string) error {
	fix, err := fixStatus(tx, decision)
	if err != nil {
		return err
	}
	if fix == nil {
		f.State, f.Decider = CorrectionUnordered, Coordinator // Only the coordinator orders.
		return nil
	}
	f.CorrectionTicket = fix.Ticket
	gone, err := isWithdrawn(tx, fix.Ticket)
	switch {
	case err != nil:
		return err
	case gone:
		f.State = CorrectionWithdrawn
	case fix.Recheck != nil && fix.Recheck.Result == "met":
		f.State = ""
	case fix.Recheck != nil:
		f.State, f.Since = CorrectionUnresolved, fix.Recheck.Recorded
	case fix.IntegratedVersion != "":
		f.State, f.Decider = CorrectionUnchecked, ""
	default:
		f.State, f.Decider = CorrectionOrdered, ""
	}
	return nil
}

func (s *Store) functional(output string) (d FunctionalDesign, err error) {
	raw, err := s.project.Revision(output)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &d)
	}
	return d, err
}

// designName is the assignment that a design was made for.
func designName(q queryer, output string) (name string, err error) {
	err = q.QueryRow(`SELECT d.assignment FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source WHERE p.output=? LIMIT 1`, output).Scan(&name)
	return name, err
}

// title is what the ticket is called where it was last ordered or planned.
func (s *Store) title(q queryer, ticket string) (string, error) {
	t, err := s.described(q, ticket)
	return t.Title, err
}

// described has the title, the kind and the mark of a ticket, from its order
// or else from its plan.
func (s *Store) described(q queryer, ticket string) (d PlannedTicket, err error) {
	var order, plan string
	err = q.QueryRow(`SELECT coalesce((SELECT json_extract(details,'$.Title') FROM tickets WHERE ticket=?1),''),
 coalesce((SELECT json_extract(details,'$.Kind') FROM tickets WHERE ticket=?1),''),
 (SELECT json_extract(details,'$.Sensitive') FROM tickets WHERE ticket=?1),
 coalesce((SELECT revision FROM ticket_details WHERE ticket=?1 ORDER BY rowid DESC LIMIT 1),''),
 coalesce((SELECT p.revision FROM plan_tickets t JOIN plans p USING(revision) WHERE t.ticket=?1 ORDER BY p.rowid DESC LIMIT 1),'')`, ticket).Scan(&d.Title, &d.Kind, &d.Sensitive, &order, &plan)
	if err != nil || d.Title != "" {
		return d, err
	}
	if order != "" {
		var o Order
		raw, err := s.project.Revision(order)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &o)
		}
		return PlannedTicket{Title: o.Title, Kind: o.Kind, Sensitive: o.Sensitive}, err
	}
	var p ImplementationPlan
	raw, err := s.project.Revision(plan)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &p)
	}
	for _, t := range p.Tickets {
		if t.Ticket == ticket {
			d = t
		}
	}
	return d, err
}

func list[T any](tx *sql.Tx, scan func(*sql.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []T
	for rows.Next() {
		var item T
		if err = scan(rows, &item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// Party is a role and what it is responsible for: the design assignment of a
// designer, the stage of a reviewer or the title of an implementer's ticket.
type Party struct{ Role, About string }

// The other roles are Coordinator, Planner, FunctionalQA, CodeReview and the test engineer.
const (
	Manager     = "manager"
	Architect   = "architect"
	Designer    = "designer"
	Proposer    = "interface designer"
	Implementer = "implementer"
)

func (s *Store) party(q queryer, session project.Session) (Party, error) {
	if session == s.project.Manager {
		return Party{Role: Manager}, nil
	}
	var job, ticket string
	err := q.QueryRow(`SELECT coalesce((SELECT job FROM initial_launches WHERE home=?1 AND session=?2),''),
 coalesce((SELECT ticket FROM targets WHERE home=?1 AND session=?2 LIMIT 1),'')`, session.Home, session.ID).Scan(&job, &ticket)
	if err != nil {
		return Party{}, err
	}
	if job != "" {
		return partyOf(q, job)
	}
	title, err := s.title(q, ticket)
	return Party{Implementer, title}, err
}

func partyOf(q queryer, job string) (p Party, err error) {
	err = q.QueryRow(`SELECT CASE WHEN ?1=e.coordinator THEN 'coordinator' WHEN ?1=e.architecture THEN 'architect' WHEN ?1='planner' OR ?1 LIKE 'planner-%' THEN 'planner' WHEN ?1='test-engineer' THEN 'test engineer'
  WHEN ?1 LIKE 'design-%' THEN 'designer' WHEN ?1 LIKE 'functional-qa:%' THEN 'functional-qa' WHEN ?1 LIKE 'code-review:%' THEN 'code-review' ELSE 'interface designer' END,
 coalesce((SELECT assignment FROM design_reviews WHERE ?1 IN ('design-'||ref,'planner-'||ref)),(SELECT stage FROM code_requests WHERE job=?1),
  (SELECT stage FROM normal_coverage WHERE release_key=substr(?1,instr(?1,':')+1)),'') FROM production_entry e`, job).Scan(&p.Role, &p.About)
	return p, err
}
