package work_test

import (
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A withdrawn ticket will never land. The stage it belonged to must still be
// possible to finish and accept, with other work in its place.
func TestWithdrawnTicketLeavesItsStage(t *testing.T) {
	t.Run("beside finished work", func(t *testing.T) { checkWithdrawnTicket(t, false) })
	t.Run("alone", func(t *testing.T) { checkWithdrawnTicket(t, true) })
}

func checkWithdrawnTicket(t *testing.T, alone bool) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture allowance", 2))
	first, second, publications := []string{"wrong"}, []string{"right"}, map[string]string{"right": "main-right"}
	if !alone {
		first, second, publications["good"] = append(first, "good"), append(second, "good"), "main-good"
	}
	one := f.plan(f.read, "read", "", first...)
	if !alone {
		f.land(f.start("good", f.order(one, "good")).Attempt, "")
	}
	f.start("wrong", f.order(one, "wrong"))
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "wrong", Reason: "the wrong way"}, false))
	if d, err := f.s.Demand(work.Supply{}, 4); err != nil || d == nil || !slices.Equal(d.Unordered, []string{"wrong"}) {
		t.Fatal("nobody asked for a replacement", d, err)
	}
	again := work.ImplementationPlan{PlanningRequest: f.read, Previous: one, Sequence: "changed", Verification: "show"}
	for _, id := range first {
		again.Tickets = append(again.Tickets, work.PlannedTicket{Ticket: id, Stage: "read", Title: "Title " + id, Description: id, Size: "small"})
	}
	if _, err := f.s.RecordPlan(f.planner, again); err == nil || !strings.Contains(err.Error(), "wrong was withdrawn") {
		t.Fatal("planned withdrawn work", err)
	}
	two := f.plan(f.read, "read", one, second...)
	f.land(f.start("right", f.order(two, "right")).Attempt, "")
	if ripe := judged(t, f.s, work.Assessable); len(ripe) != 1 || ripe[0].Version != "main-right" {
		t.Fatal(ripe)
	}
	_, err := f.s.Assess(f.coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-right", Evidence: "shown"},
		work.Coverage{Version: "main-right", Publications: publications})
	f.must(err)
}

// One ticket can serve stages of two designs. Finished, it must not keep one
// stage waiting for a change in the design of the other.
func TestSharedTicketCountsForEachDesignAlone(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner, coordinator := project.Session{Home: p.Manager.Home, ID: "planner"}, project.Session{Home: p.Manager.Home, ID: "coordinator"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	role, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(role, coordinator))
	one, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Both", Description: "Read and edit", Size: "small"}}})
	must(err)
	must(s.AssignPlanning(edit))
	two, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: edit, Sequence: "with T", Verification: "edit", Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: one.Revision}}})
	must(err)
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "T", Plans: []string{one.Revision, two.Revision}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	must(err)
	a, err := s.Take("T", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker"}}))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(a.Attempt)
	must(err)
	must(s.Observe(a.Attempt, work.Observation{Base: "base", QueueID: "queue", Combined: "main", Evidence: "check"}))
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "return", Reason: "edit differently", Evidence: "new case"})
	must(err)
	if told := judged(t, s, work.Assessable); len(told) != 1 || told[0].Subject != "read" {
		t.Fatal(told)
	}
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: read.Output}, IntegratedVersion: "main", Evidence: "shown"}, work.Coverage{Version: "main", Publications: map[string]string{"T": "main"}})
	must(err)
}
