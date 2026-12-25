package work

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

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
