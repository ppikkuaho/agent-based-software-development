package work_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// Protects: a planner is asked once for each list of its own tickets that could
// be ordered now. If it is not asked when a merge makes the next one possible,
// the project stands idle; if it is asked for anything else, that costs a turn
// for nothing.
func TestEachPlannerIsAskedOnceForEachList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "test", filepath.Join(home, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := work.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stage := func(name string, requires ...string) work.FunctionalStage {
		return work.FunctionalStage{Stage: name, Criteria: name, Requires: requires}
	}
	o := worktest.Offer(t, p, s, stage("a", "c"), stage("later", "a")) // The stage c is of another design and holds up nothing.
	a := worktest.Released(t, p, s, o.Output)
	b, c := o.Another(t, p, s, "b", stage("b")), o.Another(t, p, s, "c", stage("c"))
	by := func(planner string) production {
		return production{t: t, p: p, s: s, planner: project.Session{Home: home, ID: planner}}
	}
	A, B := by(work.Planner), by("planner-b")
	worktest.Plan(t, p, s, work.Planner, a)
	worktest.Plan(t, p, s, "planner-b", b)
	ticket := func(name, stage string, requires ...string) work.PlannedTicket {
		return work.PlannedTicket{Ticket: name, Stage: stage, Title: name, Description: name, Size: "small", Requires: requires}
	}
	planned, err := s.RecordPlan(A.planner, work.ImplementationPlan{PlanningRequest: a, Sequence: "any", Verification: "show",
		Tickets: []work.PlannedTicket{ticket("A1", "a"), ticket("A2", "a", "A1"), ticket("A3", "later")}})
	A.must(err)
	planA, planB := planned.Revision, B.plan(b, "b", "", "B1", "B2")
	A.must(s.SetAllowance(p.Manager, "fixture", 5))

	// told tells every request as Execution does.
	told := func(when string, want ...string) {
		t.Helper()
		due, err := s.Demands(work.Supply{})
		A.must(err)
		var got []string
		for _, d := range due {
			heard, err := s.Tell(d.Planner, d.Fact, "more")
			A.must(err)
			if heard {
				got = append(got, fmt.Sprint(d.Planner.ID, " ", d.More, " ", d.Unordered))
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: told %q, want %q", when, got, want)
		}
	}
	told("at first", "planner 5 [A1]", "planner-b 5 [B1 B2]")
	told("the same lists")
	first := A.order(planA, "A1")
	told("nothing left for A")
	A.land(A.start("A1", first).Attempt)
	told("after the merge that A2 needs", "planner 5 [A2]")
	B.order(planB, "B1")
	hold := B.review(b, b.Release, "hold")
	told("during a hold")
	B.review(b, hold, "release")
	told("after an order of B and the release", "planner-b 5 [B2]")
	A.must(s.TakeBack(p.Manager, work.Ended{Ticket: "B1", Reason: "early"}))
	told("after it was taken back")
	A.must(s.AssignPlanning(work.Planner, c))
	A.land(A.start("A2", A.order(planA, "A2")).Attempt)
	told("while A owes a plan")
	A.plan(c, "c", "", "C1")
	told("after that plan, with the stage that A3 needs on main", "planner 5 [A3 C1]")
}
