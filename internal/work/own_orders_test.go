package work_test

import (
	"errors"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: a planner has all it needs for its own design and can change
// nothing of another's, and a question about a ticket reaches whoever settled
// it. A wrong refusal stops the flow of orders. With one planner none of it shows.
func TestEachPlannerOrdersForItsOwnDesign(t *testing.T) {
	p, s, read, edit := planningPair(t)
	agent := func(id string) project.Session { return project.Session{Home: p.Manager.Home, ID: id} }
	a := production{t, p, s, agent("planner"), agent("coordinator"), read, edit}
	b := a
	b.planner = agent("b")
	name := "planner-REF"
	inv, err := work.Inspect(p)
	a.must(err)
	attach := func(job string, actor project.Session) {
		t.Helper()
		r, err := s.ReserveInitial(job, t.TempDir())
		a.must(err)
		a.must(s.AttachInitial(r, actor))
	}
	attach(inv.Entry.CoordinatorJob, a.coordinator)
	for _, c := range []struct {
		job     string
		design  work.PlanningRequest
		planner project.Session
	}{{work.Planner, read, a.planner}, {name, edit, b.planner}} {
		r, err := s.TakeFirstPlanning(c.job, c.design, t.TempDir())
		a.must(err)
		a.must(s.AttachInitial(r, c.planner))
	}
	a.must(s.SetAllowance(p.Manager, "fixture", 9))

	refused := func(try func() error) {
		t.Helper()
		before := contents(t, p)
		if err := try(); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("not refused:", err)
		}
		if contents(t, p) != before {
			t.Fatal("a refusal changed the records")
		}
	}
	detail := func(ticket string) work.TicketDetail {
		d := work.TicketDetail{Ticket: ticket, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
		if ticket == "B" || ticket == "C" {
			d.RequiresStages = []work.StageRef{{Stage: "read", Revision: read.Output}}
		}
		return d
	}
	direct := func(ticket string) work.TicketDetail {
		d := detail(ticket)
		d.Title, d.Reason, d.Acceptance = "Repair "+ticket, "a fault", "it works"
		return d
	}
	orders := func(actor project.Session, d work.TicketDetail) func() error {
		return func() error { _, err := s.Detail(actor, d); return err }
	}
	back := func(actor project.Session, ticket string) func() error {
		return func() error { return s.TakeBack(actor, work.Ended{Ticket: ticket, Reason: "early"}) }
	}
	record := func(actor project.Session, d work.TicketDetail) string {
		t.Helper()
		r, err := s.Detail(actor, d)
		a.must(err)
		return r.Revision
	}

	// Each its own plan, orders and orders taken back, and none of the other.
	first := a.plan(read, "read", "", "A", "S")
	plan := work.ImplementationPlan{PlanningRequest: edit, Sequence: "any", Verification: "show",
		Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "S", Plan: first}}}
	for _, ticket := range []string{"B", "C"} {
		plan.Tickets = append(plan.Tickets, work.PlannedTicket{Ticket: ticket, Stage: "edit", Title: "Title " + ticket, Description: ticket, Size: "small"})
	}
	refused(func() error { _, err := s.RecordPlan(a.planner, plan); return err })
	second, err := s.RecordPlan(b.planner, plan)
	a.must(err)
	latest := map[string]string{}
	for _, c := range []struct {
		own, other project.Session
		ticket     string
	}{{a.planner, b.planner, "A"}, {b.planner, a.planner, "B"}} {
		refused(orders(c.other, detail(c.ticket)))
		d := detail(c.ticket)
		d.Previous = record(c.own, d)
		refused(back(c.other, c.ticket))
		a.must(back(c.own, c.ticket)())
		latest[c.ticket] = record(c.own, d)
		refused(back(c.other, c.ticket))
	}

	// The one that has a shared ticket orders it, for both plans.
	both := detail("S")
	both.Plans = []string{first, second.Revision}
	refused(orders(b.planner, both))
	refused(orders(b.planner, detail("S")))
	a.land(a.start("S", record(a.planner, both)).Attempt)
	a.land(a.start("A", latest["A"]).Attempt)
	a.start("B", latest["B"]) // It needs the stage of A and S.

	// An order that its own plan has left out is still its planner's to take back.
	record(b.planner, detail("C"))
	plan.Previous, plan.Tickets = second.Revision, plan.Tickets[:1]
	third, err := s.RecordPlan(b.planner, plan)
	a.must(err)
	a.must(back(b.planner, "C")())

	// Without a design it is planner's, or the architect's.
	if _, err = s.Detail(b.planner, direct("D")); !errors.Is(err, work.ErrAuthority) || !strings.Contains(err.Error(), "is planned by planner") {
		t.Fatal("does not say whom to ask:", err)
	}
	if _, err = s.Detail(b.planner, detail("D")); !errors.Is(err, work.ErrAuthority) || !strings.Contains(err.Error(), "no plan in force has ticket D") {
		t.Fatal("does not say that the name is in no plan:", err)
	}
	waiting := record(a.planner, direct("D"))
	plan.Previous = third.Revision
	plan.Tickets = append(plan.Tickets, work.PlannedTicket{Ticket: "D", Stage: "edit", Title: "Title D", Description: "D", Size: "small"})
	if _, err = s.RecordPlan(b.planner, plan); !errors.Is(err, work.ErrChanged) {
		t.Fatal("a plan took the name of an order without a design:", err)
	}
	a.start("D", waiting)
	architects := a.start("H", record(agent("architect"), direct("H")))
	a.start("O", record(agent("architect"), direct("O")))

	// A question reaches whoever settled the ticket, also from a correction of it.
	fix := func(ticket string, job work.ReviewJob) {
		t.Helper()
		report := a.report(job, "review-"+ticket, work.Finding{Condition: "last line", Evidence: "lost", Consequence: "missing"})
		d, err := s.DecideFinding(p.Manager, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "it is there"})
		a.must(err)
		_, err = s.IssueFix(a.coordinator, work.FixRequest{Decision: d.Revision, Ticket: ticket, Title: "t", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
		a.must(err)
		revision, err := s.ProductionOrder(ticket)
		a.must(err)
		a.start(ticket, revision)
	}
	job, err := s.RequestCode(p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "edit", Revision: edit.Output}, IntegratedVersion: "main-T"}, Key: "k", Assignment: "look"}, []string{"main-T"})
	a.must(err)
	fix("fix-B", job)
	a.land(architects.Attempt)
	due := starting(t, s, work.CodeReview)
	if len(due) != 1 {
		t.Fatal("reviews due:", due)
	}
	fix("fix-H", due[0].Review)
	s.ForgetWhoOrdered(t, "O")
	for from, want := range map[string]string{
		"worker-A": "planner", "worker-S": "planner", "worker-B": "b", "worker-fix-B": "b",
		"worker-D": "planner", "worker-H": "architect", "worker-fix-H": "architect", "worker-O": "planner",
		"manager": "planner", "coordinator": "planner", "architect": "planner", "b": "planner",
	} {
		m, err := s.Send(agent(from), work.Planner, 0, "what is meant?")
		a.must(err)
		if m.Recipient() != agent(want) {
			t.Errorf("a question from %s reached %s, want %s", from, m.To, want)
		}
	}
	m, err := s.Send(p.Manager, name, 0, "by name")
	a.must(err)
	if m.Recipient() != b.planner {
		t.Error("by its name", m.To)
	}
}
