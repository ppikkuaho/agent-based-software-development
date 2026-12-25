package work

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Span is a time that has not ended if To is zero.
type Span struct{ From, To time.Time }

// OpenWork has the times in which a ticket was in a plan in force, or ordered
// without one, and no implementer had had it yet; and those in which it waited
// for another one. A ticket can have several, also at the same time. Whether it
// could have started then is not looked at.
func (s *Store) OpenWork() ([]Span, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// attempt is the one that ends the wait. What replaces a plan is the next one
	// of its job, or the first of a later job for the same design.
	all, err := list(tx, func(r *sql.Rows, o *Span) error { return r.Scan(moment{&o.From}, moment{&o.To}) }, `WITH open AS (
 SELECT t.ticket,1 AS attempt,p.recorded AS since,(SELECT n.recorded FROM plans n JOIN planner_assignments m USING(job) JOIN planning_reviews s ON s.ref=m."release"
   WHERE n.previous=p.revision AND n.job=p.job OR s.source=r.source AND m.rowid>a.rowid ORDER BY julianday(n.recorded) LIMIT 1) AS until
  FROM plan_tickets t JOIN plans p USING(revision) JOIN planner_assignments a USING(job) JOIN planning_reviews r ON r.ref=a."release"
 UNION ALL SELECT ticket,1,recorded,(SELECT recorded FROM (SELECT recorded FROM ticket_details WHERE ticket=d.ticket AND previous=d.revision
   UNION ALL SELECT recorded FROM orders_taken_back WHERE revision=d.revision) ORDER BY julianday(recorded) LIMIT 1)
  FROM ticket_details d WHERE revision IN `+orderedUndesigned+`
 UNION ALL SELECT ticket,1,ordered,(SELECT recorded FROM finding_decisions WHERE previous=f.decision) FROM finding_fixes f
 UNION ALL SELECT ticket,attempt+1,recorded,NULL FROM taken)
SELECT since,coalesce((SELECT at FROM (SELECT o.until AS at UNION ALL SELECT started FROM attempts WHERE ticket=o.ticket AND attempt=o.attempt
  UNION ALL SELECT recorded FROM started_decisions WHERE ticket=o.ticket AND decision='withdraw') WHERE at IS NOT NULL ORDER BY julianday(at) LIMIT 1),'') FROM open o`)
	var result []Span
	for _, o := range all {
		if o.To.IsZero() || o.To.After(o.From) { // A later plan can still have a started ticket.
			result = append(result, o)
		}
	}
	return result, err
}

// Matter is something that is open in this project. Name is short and for people.
// Ref tells it from others of that name, and a design from itself in another state.
type Matter struct{ Name, Ref string }

// Open is the one question what is open: while it has an answer, nothing is
// finished. What each waits for, the questions say that it asks.
func (s *Store) Open() ([]Matter, error) {
	progress, p1 := s.Progress()
	tickets, p2 := s.Tickets()
	orders, p3 := s.Orders()
	decisions, p4 := s.Decisions()
	findings, p5 := s.OpenFindings()
	duties, p6 := s.Duties()
	roles, p7 := s.Due()
	if err := errors.Join(p1, p2, p3, p4, p5, p6, p7); err != nil {
		return nil, err
	}
	return Matters(progress, tickets, orders, decisions, findings, duties, roles), nil
}

// Matters is Open for whoever has asked these questions already.
func Matters(progress []AssignmentProgress, tickets []TicketProgress, orders Orders, decisions []Decision, findings []FindingProgress, duties []Duty, roles []Party) []Matter {
	roles = slices.Clone(roles)
	var open []Matter
	add := func(what, name string, ref ...any) {
		m := Matter{Name: what}
		if name != "" {
			m.Name += fmt.Sprintf(" %q", name)
		}
		m.Ref = m.Name + fmt.Sprint(ref...)
		open = append(open, m)
	}
	for _, a := range progress {
		if a.State != Planned && a.State != Replaced { // This has the manager's decision about it too.
			add("the design", a.Name, a.State)
		}
		for _, p := range a.Stages {
			if p.State != Closed { // This has the coordinator's.
				add("stage", p.Stage, p.Revision)
			}
		}
	}
	for _, t := range tickets {
		add("ticket", t.Title, t.Ticket)
	}
	for _, o := range orders.Orders {
		add("the order of ticket", o.Title, o.Ticket)
	}
	for _, title := range orders.Unordered {
		add("the planned ticket", title)
	}
	if slices.ContainsFunc(decisions, func(d Decision) bool { return d.Kind == Unstaffed }) {
		add("the number of implementers", "")
	}
	for _, f := range findings { // Also those that somebody has to decide about.
		add("a finding in", f.Stage.Stage, f.FindingRef)
	}
	for _, d := range duties {
		if d.Kind == Review && d.Decision != "" {
			add("the check of a correction in", d.About, d.Decision)
		} else {
			roles = append(roles, d.Party)
		}
	}
	for _, r := range roles {
		switch {
		case r.Role == FunctionalQA:
			add("QA of", r.About)
		case r.Role == CodeReview:
			add("the code review of", r.About)
		case r.Role == Architect && r.About == "":
			add("the architecture", "")
		case r.About == "":
			add("the start of the "+r.Role, "")
		case !slices.ContainsFunc(progress, func(a AssignmentProgress) bool { return a.Name == r.About && a.State != Planned && a.State != Replaced }):
			add("the design", r.About) // It is not in the architecture any more.
		}
	}
	return open
}

// Advanced grows only with progress: the attempts begun and the tickets ended.
// Messages do not count, or the answers to a notice would set off the next one.
func (s *Store) Advanced() (n int64, err error) {
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM attempts)+(SELECT count(*) FROM tickets WHERE completed IS NOT NULL OR ticket IN (SELECT ticket FROM withdrawn))`).Scan(&n)
	return n, err
}

// Finished is the last assignment under which a stage was accepted or a ticket
// merged, and how many stages of a design were accepted. If nothing is open,
// they are closed.
func (s *Store) Finished() (assignment string, closed int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	e, err := entry(tx, s.project.Manager)
	if err != nil || e == nil {
		return "", 0, err
	}
	var last time.Time
	err = tx.QueryRow(`SELECT (SELECT count(*) FROM acceptances WHERE revision NOT IN `+undesigned+`),coalesce((SELECT at FROM
 (SELECT accepted AS at FROM acceptances UNION ALL SELECT recorded FROM completions) ORDER BY julianday(at) DESC LIMIT 1),'')`).Scan(&closed, moment{&last})
	if err != nil {
		return "", 0, err
	}
	changes, err := assignmentChanges(tx, 0)
	for i, c := range changes {
		var since time.Time
		if err = (moment{&since}).Scan(c.Recorded); err != nil {
			return "", 0, err
		}
		if since.After(last) {
			changes = changes[:i]
			break
		}
	}
	return e.inForce(changes), closed, err
}
