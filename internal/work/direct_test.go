package work_test

import (
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A ticket without a design is reviewed exactly once, for the merged version,
// and stops for no design. Its worktrees are deleted once nothing of it is open,
// and not before.
func TestTicketWithoutADesign(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "test", 1))
	d := work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "a fault of the tool", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	if _, err := f.s.Detail(f.planner, d); err == nil {
		t.Fatal("ordered without a criterion")
	}
	d.Acceptance = "it works again"
	needs := d
	needs.RequiresStages = []work.StageRef{{Stage: "read", Revision: f.read.Output}}
	if _, err := f.s.Detail(f.planner, needs); err == nil {
		t.Fatal("ordered although it would not wait for the stage it names")
	}
	r, err := f.s.Detail(f.planner, d)
	f.must(err)
	if o := ask(t, f.p, (*work.Store).Orders); len(o.Orders) != 1 || o.Orders[0].Title != "Repair" || o.Orders[0].Needs != "" {
		t.Fatal(o)
	}
	target := f.start("D", r.Revision)
	done := func(when string, want ...work.Done) {
		t.Helper()
		got := ask(t, f.p, (*work.Store).Done)
		for i := range got {
			if got[i].Evidence != "" { // a folder of the fixture
				got[i].Evidence = "review"
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: got %+v, want %+v", when, got, want)
		}
	}
	done("at work")
	f.review(f.read, f.read.Release, "return")
	f.must(f.s.MayRun(target.Attempt))
	f.land(target.Attempt)
	due := starting(t, f.s, work.CodeReview, work.FunctionalQA)
	if len(due) != 1 || due[0].Review.IntegratedVersion != "main-D" {
		t.Fatal(due)
	}
	job := due[0].Review
	done("not reviewed")
	call, err := f.s.PrepareReview(job, []string{"main-D"})
	f.must(err)
	if in := call.Input(); in.Architecture == "" || in.Assignment == "" || in.Design != d.Reason || in.Criteria != d.Acceptance || in.Request != "" || !slices.Equal(in.Tickets, []string{"D"}) {
		t.Fatalf("%+v", in)
	}
	report := f.report(job, "reviewer", work.Finding{Condition: "c", Evidence: "e", Consequence: "q"})
	done("open finding")
	decided, err := f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"})
	f.must(err)
	fix, err := f.s.IssueFix(f.coordinator, work.FixRequest{Decision: decided.Revision, Ticket: "F", Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)
	d.Ticket = "F"
	if _, err = f.s.Detail(f.planner, d); err == nil {
		t.Fatal("ordered under the name of a fix, so it would never start")
	}
	fixing := f.start("F", fix.Revision)
	done("correction at work")
	f.land(fixing.Attempt)
	done("not rechecked")
	_, err = f.s.RecordRecheck(project.Session{Home: f.p.Manager.Home, ID: "reviewer"}, work.Recheck{Decision: decided.Revision, IntegratedVersion: "main-F", Result: "met", ConditionEvidence: "seen", AffectedBehavior: "none"})
	f.must(err)
	roots := []work.Done{{Root: target.Root, Implementer: target.Session}, {Root: fixing.Root, Implementer: fixing.Session}}
	slices.SortFunc(roots, func(a, b work.Done) int { return strings.Compare(a.Root, b.Root) })
	done("finished", append(roots, work.Done{Job: job.Job, Evidence: "review"}, work.Done{Job: job.Job, Decision: decided.Revision})...)
	if len(starting(t, f.s, work.CodeReview)) != 0 || len(judged(t, f.s, work.Assessable)) != 0 || len(ask(t, f.p, (*work.Store).OpenFindings)) != 0 {
		t.Fatal("something was left")
	}
	for _, a := range ask(t, f.p, (*work.Store).History).Assignments {
		for _, s := range a.Stages {
			if s.Stage == "Repair" {
				t.Fatal("counted as a stage")
			}
		}
	}
	_, err = f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: job.StageVersion, Key: "more", Assignment: "look again"}, []string{"main-D"})
	f.must(err)
	if more := starting(t, f.s, work.CodeReview); len(more) != 1 {
		t.Fatal(more)
	}
	done("another review")

	d.Ticket = "W"
	r, err = f.s.Detail(f.planner, d)
	f.must(err)
	f.start("W", r.Revision)
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "W", Reason: "not needed"}, false))
	done("withdrawn, never merged")
}
