package work_test

import (
	"encoding/json"
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: with several planners each design and each ticket has exactly one,
// also when a plan links, replaces or leaves out a ticket. A wrong answer
// refuses the right planner, or sends a question to one who never saw the design.
func TestWhoseDesign(t *testing.T) {
	p, s, read, edit := planningPair(t)
	agent := func(id string) project.Session { return project.Session{Home: p.Manager.Home, ID: id} }
	f := production{t, p, s, agent("planner"), agent("coordinator"), read, edit}
	raw, err := p.Revision(read.Output)
	f.must(err)
	var design work.FunctionalDesign
	f.must(json.Unmarshal([]byte(raw), &design))
	readers := "planner-" + design.Review
	given := func(want map[string]string) {
		t.Helper()
		inv, err := work.Inspect(p)
		f.must(err)
		if len(inv.PlannerAssignments) != len(want) {
			t.Fatal(inv.PlannerAssignments)
		}
		for _, a := range inv.PlannerAssignments {
			if a.Planner != want[a.Job] {
				t.Fatal(a.Job, "is with", a.Planner, "want", want[a.Job])
			}
		}
	}
	plans := func(want map[string]string) {
		t.Helper()
		for ticket, planner := range want {
			if got, err := s.TicketPlanner(ticket); err != nil || got != planner {
				t.Errorf("%s is planned by %s, want %s (%v)", ticket, got, planner, err)
			}
		}
	}

	first, err := s.TakeFirstPlanning(work.Planner, edit, t.TempDir())
	f.must(err)
	f.must(s.AttachInitial(first, f.planner))
	second, err := s.TakeFirstPlanning(readers, read, t.TempDir())
	f.must(err)
	given(map[string]string{edit.Job: work.Planner, read.Job: readers})
	f.must(s.NotStarted(second, "exec failed"))
	given(map[string]string{edit.Job: work.Planner})
	second, err = s.TakeFirstPlanning(readers, read, t.TempDir())
	f.must(err)
	f.must(s.AttachInitial(second, agent("reader's")))
	inv, err := work.Inspect(p)
	f.must(err)
	role, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
	f.must(err)
	f.must(s.AttachInitial(role, f.coordinator))

	// The page has its design in both forms, and the figures its role.
	duties, err := s.Duties()
	f.must(err)
	owes := map[string]string{}
	for _, d := range duties {
		if d.Role == work.Planner {
			owes[d.Job] = d.About
		}
	}
	if len(owes) != 2 || owes[work.Planner] != "editor" || owes[readers] != "reader" {
		t.Fatal(owes)
	}
	agents, err := s.Agents()
	f.must(err)
	for _, a := range agents {
		if a.Job == readers && a.Party != (work.Party{Role: work.Planner, About: "reader"}) {
			t.Fatal(a)
		}
	}

	// Until each planner may record its own, `planner` writes for both. Whose
	// it is follows from the assignment.
	recorded := func(want map[string]int) {
		t.Helper()
		all, err := s.Recorded()
		f.must(err)
		for by, n := range want {
			if len(all[by]) != n {
				t.Errorf("%s recorded %d, want %d", by, len(all[by]), n)
			}
		}
	}
	f.must(s.SetAllowance(p.Manager, "fixture", 9))
	old := f.plan(read, "read", "", "T", "left", "open")
	shared, err := s.RecordPlan(f.planner, work.ImplementationPlan{PlanningRequest: edit, Sequence: "any", Verification: "show",
		Shared:  []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: old}},
		Tickets: []work.PlannedTicket{{Ticket: "E", Stage: "edit", Title: "E", Description: "E", Size: "small"}}})
	f.must(err)
	recorded(map[string]int{"planner": 1, "reader's": 1})
	plans(map[string]string{"T": readers, "E": work.Planner, "unknown": work.Planner})
	both, err := s.Detail(f.planner, work.TicketDetail{Ticket: "T", Plans: []string{old, shared.Revision}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)
	left := f.order(old, "left")
	recorded(map[string]int{"planner": 1, "reader's": 3})
	f.land(f.start("T", both.Revision).Attempt)
	f.start("left", left)
	direct, err := s.Detail(f.planner, work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)
	recorded(map[string]int{"planner": 2, "reader's": 3})
	plans(map[string]string{"D": work.Planner})
	f.start("D", direct.Revision)

	job, err := s.RequestCode(p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: read.Output}, IntegratedVersion: "main-T"}, Key: "k", Assignment: "look"}, []string{"main-T"})
	f.must(err)
	report := f.report(job, "code", work.Finding{Condition: "last line", Evidence: "lost", Consequence: "missing"})
	decision, err := s.DecideFinding(p.Manager, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "it is there"})
	f.must(err)
	_, err = s.IssueFix(f.coordinator, work.FixRequest{Decision: decision.Revision, Ticket: "K", Title: "t", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)
	plans(map[string]string{"T": readers, "left": readers, "D": work.Planner, "K": readers})

	// A later version stays with its planner, whoever else is free.
	f.must(s.ReturnDesign(f.review(read, read.Release, "return")))
	design.Design = "corrected"
	fixed, err := s.OfferFunctional(agent("designer"), design)
	f.must(err)
	next := work.PlanningRequest{Job: fixed.PlanningJob, Output: fixed.Output}
	next.Release = f.review(next, "", "release")
	if _, err = s.TakeFirstPlanning("planner-another", next, t.TempDir()); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("given to another planner", err)
	}
	given(map[string]string{edit.Job: work.Planner, read.Job: readers})
	f.must(s.AssignPlanning(next))
	given(map[string]string{edit.Job: work.Planner, read.Job: readers, next.Job: readers})
	f.plan(edit, "edit", shared.Revision, "E") // the link would still need T in a plan
	f.plan(next, "read", "", "anew")
	plans(map[string]string{"T": readers, "left": readers, "K": readers, "anew": readers, "E": work.Planner})

	h, err := s.History()
	f.must(err)
	planners := 0
	for _, c := range h.Conversations {
		if c.Role == work.Planner {
			planners++
		}
	}
	if planners != 2 {
		t.Fatal("planners in the figures", planners)
	}
}
