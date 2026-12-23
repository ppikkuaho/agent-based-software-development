package work_test

import (
	"errors"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A review that starts with a replaced assignment judges the work against what
// nobody wants any more, and its report looks like any other. A stage designed
// before the change must be recognisable, or its reviewer reports a change of
// direction as a mistake; one released again must not be excused by it.
func TestReviewGetsTheAssignmentInForce(t *testing.T) {
	p, s, read, _ := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv, err := work.Inspect(p)
	must(err)
	first := inv.Entry.AssignmentRevision
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	launch, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, planner))
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	plan, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read", Size: "small"}}})
	must(err)
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "T", Plans: []string{plan.Revision}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	must(err)
	a, err := s.Take("T", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker"}}))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(a.Attempt)
	must(err)
	must(s.Observe(a.Attempt, work.Observation{Base: "base", QueueID: "queue", Combined: "tip", Evidence: "check"}))
	job, err := s.RequestCode(p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: read.Output}, IntegratedVersion: "tip"}, Key: "one", Assignment: "look"}, []string{"tip"})
	must(err)

	change := func(previous, text, decision string) work.AssignmentChange {
		t.Helper()
		ref, err := p.Retain(text)
		must(err)
		c, err := s.ChangeAssignment(p.Manager, work.AssignmentChange{AssignmentRevision: ref, Previous: previous, Decision: decision})
		must(err)
		return c
	}
	prepare := func(inForce string, since ...work.AssignmentChange) work.ReviewCall {
		t.Helper()
		call, err := s.PrepareReview(job, []string{"tip"})
		must(err)
		in := call.Input()
		text, err := p.Revision(inForce)
		must(err)
		if in.AssignmentRevision != inForce || in.Assignment != text || in.Criteria != "preserve lines" || in.Design != "reader design" || in.DesignBasis != "reader input" {
			t.Fatal("wrong requirement", in)
		}
		if len(in.ChangesSinceDesigned) != len(since) || (in.AssignmentWhenDesigned != nil) != (len(since) != 0) {
			t.Fatal("designed before", in.AssignmentWhenDesigned, in.ChangesSinceDesigned, "want", since)
		}
		for i, c := range since {
			if in.ChangesSinceDesigned[i] != c {
				t.Fatal(in.ChangesSinceDesigned)
			}
		}
		if len(since) != 0 {
			if text, err = p.Revision(since[0].Previous); err != nil || *in.AssignmentWhenDesigned != (work.DesignedUnder{AssignmentRevision: since[0].Previous, Assignment: text}) {
				t.Fatal(in.AssignmentWhenDesigned, err)
			}
		}
		return call
	}
	refused := func(call work.ReviewCall) {
		t.Helper()
		// Only a refusal is tried again without a word to the coordinator.
		if _, err := s.TakeReview(call, t.TempDir()); !work.Refused(err) {
			t.Fatal("started with a replaced assignment", err)
		}
	}
	review := func(previous, decision string) string {
		t.Helper()
		r, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: previous, Decision: decision, Reason: "after " + previous, Evidence: "checked"})
		must(err)
		return r.Ref
	}

	// Recorded times are no order: the offset of the clock changes twice a year.
	zone := time.Local
	t.Cleanup(func() { time.Local = zone })
	time.Local = time.FixedZone("summer", 3*3600)

	old := prepare(first)
	one := change(first, "count reviews", "decision 1")
	refused(old)
	old = prepare(one.AssignmentRevision, one)
	two := change(one.AssignmentRevision, "count nothing", "decision 2")
	refused(old)
	old = prepare(two.AssignmentRevision, one, two)

	time.Local = time.FixedZone("winter", 2*3600)
	again := review(read.Release, "release")
	refused(old)
	prepare(two.AssignmentRevision)

	// Back to the first text. A revision then occurs twice, and a request that
	// is sent again is still the old one.
	back := work.AssignmentChange{AssignmentRevision: first, Previous: two.AssignmentRevision, Decision: "decision 3"}
	stale := back
	stale.Previous = one.AssignmentRevision
	if _, err = s.ChangeAssignment(p.Manager, stale); err == nil {
		t.Fatal("replaced an assignment that is not in force")
	}
	if _, err = s.ChangeAssignment(planner, back); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	back, err = s.ChangeAssignment(p.Manager, back)
	must(err)
	replay, err := s.ChangeAssignment(p.Manager, work.AssignmentChange{AssignmentRevision: one.AssignmentRevision, Previous: first, Decision: "decision 1"})
	must(err)
	if replay != one {
		t.Fatal("another receipt", replay)
	}
	prepare(first, back)
	held := review(again, "hold") // It has not found that the design still fits.
	current := prepare(first, back)
	review(held, "release")
	refused(current)
	_, err = s.TakeReview(prepare(first), t.TempDir())
	must(err)

	inv, err = work.Inspect(p)
	must(err)
	if inv.Entry.AssignmentRevision != first || inv.AssignmentInForce != first || len(inv.AssignmentChanges) != 3 || inv.AssignmentChanges[2] != back {
		t.Fatal(inv.Entry, inv.AssignmentChanges)
	}
	// The coordinator has not started. Its first turn has the same rule.
	due := starting(t, s, work.Coordinator)
	change(first, "count reviews", "decision 4")
	if _, err = s.ReserveInitial(due[0].Entry, due[0].Job, t.TempDir()); !work.Refused(err) {
		t.Fatal("started with a replaced assignment", err)
	}
	due = starting(t, s, work.Coordinator)
	_, err = s.ReserveInitial(due[0].Entry, due[0].Job, t.TempDir())
	must(err)
}
