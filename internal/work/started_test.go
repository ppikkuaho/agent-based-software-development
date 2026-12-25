package work_test

import (
	"slices"
	"strings"
	"testing"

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
	first, second, mainline := []string{"wrong"}, []string{"right"}, []string{"main-right"}
	if !alone {
		first, second, mainline = append(first, "good"), append(second, "good"), append(mainline, "main-good")
	}
	one := f.plan(f.read, "read", "", first...)
	if !alone {
		f.land(f.start("good", f.order(one, "good")).Attempt)
	}
	f.start("wrong", f.order(one, "wrong"))
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "wrong", Reason: "the wrong way"}, false))
	if err := f.accept(f.read, "read"); alone && (err == nil || !strings.Contains(err.Error(), "nothing of stage read of design "+f.read.Output+" is on main")) {
		t.Fatal("a stage with only a withdrawn ticket:", err)
	}
	if d, err := f.s.Demand(work.Supply{}); err != nil || d == nil || !slices.Equal(d.Unordered, []string{"wrong"}) {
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
	f.land(f.start("right", f.order(two, "right")).Attempt)
	if ripe := judged(t, f.s, work.Assessable); len(ripe) != 1 || ripe[0].Version != "main-right" {
		t.Fatal(ripe)
	}
	_, err := f.s.Assess(f.coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-right", Evidence: "shown"}, mainline)
	f.must(err)
}
