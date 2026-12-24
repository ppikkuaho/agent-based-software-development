package work_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A ticket that two implementers could submit, or that is taken while it is
// being merged, could reach main twice. One that nobody can take keeps its
// place for as long as its agent hangs.
func TestTicketHasOneOwner(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	plan := f.plan(f.read, "read", "", "S", "T S", "U T")
	f.land(f.start("S", f.order(plan, "S")).Attempt, "")
	revision := f.order(plan, "T")
	first := f.start("T", revision)
	take := func(actor project.Session, reason string, again bool, refused string) {
		t.Helper()
		err := f.s.End(actor, work.Ended{Ticket: "T", Reason: reason}, again)
		if (err != nil) != (refused != "") || err != nil && !strings.Contains(err.Error(), refused) {
			t.Fatalf("got %v, want %q", err, refused)
		}
	}
	for _, other := range []project.Session{first.Session, f.planner} {
		take(other, "no", true, work.ErrAuthority.Error())
	}
	take(f.p.Manager, " ", true, "reason required")
	lost := func(target work.Target, why string) {
		t.Helper()
		_, assigned := f.s.Assigned(target.Session)
		_, submitted := f.s.Record(work.Submission{Attempt: target.Attempt, Revision: "late", Run: "run"}, "notes")
		for _, err := range []error{assigned, submitted, f.s.MayRun(target.Attempt)} {
			if !errors.Is(err, work.ErrAttempt) || !strings.Contains(err.Error(), why) {
				t.Fatal("the earlier agent goes on", err)
			}
		}
	}
	next := func(number int, session string, earlier ...work.Earlier) work.Target {
		t.Helper()
		f.waits("T", "", "", "", nil)
		a, err := f.s.Take("T", revision)
		f.must(err)
		if a.Number != number || !slices.Equal(a.Earlier, earlier) || !slices.Equal(a.Order.Requires, []string{"S"}) {
			t.Fatalf("%+v", a)
		}
		target := work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: f.p.Manager.Home, ID: session}}
		f.must(f.s.Attach(target))
		return target
	}
	// Returned after a refused merge, it is still its implementer's alone.
	f.land(first.Attempt, "checks")
	first, err := f.s.Correct(f.coordinator, first.Attempt, "a mistake")
	f.must(err)
	if _, err = f.s.Take("T", revision); !errors.Is(err, work.ErrOwned) {
		t.Fatal("a second implementer beside the first", err)
	}
	take(f.coordinator, "it hangs", true, "")
	take(f.coordinator, "twice", true, "waits for another")
	lost(first, "it hangs")
	one := work.Earlier{Worktree: first.Root, Reason: "it hangs"}
	second := next(3, "second", one)

	// From the submission to the end of the merge it is nobody's to take.
	_, err = f.s.Record(work.Submission{Attempt: second.Attempt, Revision: "commit", Run: "run"}, "notes")
	f.must(err)
	take(f.p.Manager, "now", true, "is submitted")
	take(f.p.Manager, "now", false, "is submitted")
	_, _, err = f.s.BeginLanding(second.Attempt)
	f.must(err)
	take(f.p.Manager, "now", true, "is submitted")
	f.must(f.s.Observe(second.Attempt, work.Observation{Base: "base", QueueID: "queue", Failure: "checks", Evidence: "check"}))
	take(f.p.Manager, "it does not see why", true, "")
	if _, err = f.s.Correct(f.coordinator, second.Attempt, "a mistake"); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("returned to the earlier agent", err)
	}
	third := next(4, "third", one, work.Earlier{Worktree: second.Root, Reason: "it does not see why"})
	f.land(third.Attempt, "")
	take(f.p.Manager, "now", false, "is merged")

	// An implementer whose start is still under way loses it without a fault. A
	// withdrawn ticket is gone, also if it waits for its next implementer.
	unstarted, err := f.s.Take("U", f.order(plan, "U"))
	f.must(err)
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "U", Reason: "slow"}, true))
	f.must(f.s.WorkerNotStarted(unstarted))
	f.waits("U", "", "", "", nil)
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "U", Reason: "not needed"}, false))
	if o := ask(t, f.p, (*work.Store).Orders); len(o.Orders) != 0 || o.Taken != 0 {
		t.Fatal(o)
	}
	told, err := f.s.Lost()
	f.must(err)
	if len(told) != 2 || told[0].Worker != first.Session || told[1].Worker != second.Session {
		t.Fatal("told", told)
	}
	h := ask(t, f.p, (*work.Store).History)
	if a := h.Tickets[1].Attempts; len(a) != 4 || !a[0].Taken.IsZero() || a[1].Taken.IsZero() || a[2].Taken.IsZero() || !a[3].Taken.IsZero() {
		t.Fatalf("%+v", a)
	}
}

// A release that stops started work costs every implementer its turn, and a
// hold that does not stop it lets work reach main on a design in question.
func TestOnlyAHoldStopsStartedWork(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 3))
	plan := f.plan(f.read, "read", "", "T", "V", "W", "X")
	revision := f.order(plan, "W")
	running, submitted, refused := f.start("T", f.order(plan, "T")), f.start("V", f.order(plan, "V")), f.start("X", f.order(plan, "X"))
	f.land(refused.Attempt, "checks")
	sub := work.Submission{Attempt: submitted.Attempt, Revision: "commit", Run: "run"}
	_, err := f.s.Record(sub, "notes")
	f.must(err)
	quiet := func() {
		t.Helper()
		if due, err := f.s.Assign(); err != nil || slices.ContainsFunc(due, func(d work.FirstStart) bool { return d.Kind == work.Planning }) {
			t.Fatal(due, err)
		}
		owed, err := f.s.Owed()
		f.must(err)
		if slices.ContainsFunc(owed, func(o work.Owed) bool { return o.Kind == work.Planning && o.Subject == f.read.Output }) {
			t.Fatal("the planner has to compare", owed)
		}
	}
	latest := f.review(f.read, f.read.Release, "release")
	quiet()
	f.must(f.s.MayRun(running.Attempt))
	f.waits("W", "", "", "", nil)

	latest = f.review(f.read, latest, "hold")
	f.waits("W", revision, work.NeedsNewOrder, "", work.ErrStale)
	_, _, landing := f.s.BeginLanding(submitted.Attempt)
	_, submitting := f.s.Record(work.Submission{Attempt: running.Attempt, Revision: "commit", Run: "run"}, "notes")
	for _, err := range []error{f.s.MayRun(running.Attempt), landing, submitting} {
		if !errors.Is(err, work.ErrHalted) {
			t.Fatal("went on during the hold", err)
		}
	}
	// A new order would take a place and stand still in it.
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "X", Reason: "another way"}, true))
	f.waits("X", "", work.NeedsNewOrder, "", work.ErrStale)

	f.review(f.read, latest, "release")
	quiet()
	f.must(f.s.MayRun(running.Attempt))
	_, _, err = f.s.BeginLanding(submitted.Attempt)
	f.must(err)
	if ready, err := f.s.Ready(nil); err != nil || len(ready.Ready) != 2 {
		t.Fatal(ready, err)
	}

	// The same for the assignment that the design was made for.
	inv, err := work.Inspect(f.p)
	f.must(err)
	last := inv.Architecture.Reviews["reader"]
	for _, decision := range []string{"hold", "release"} {
		last, err = f.s.ReviewComparison(f.p.Manager, work.Comparison{Revision: inv.Architecture.Offer.Revision, Assignment: "reader", Previous: last.Ref, Decision: decision, Reason: decision, Evidence: "checked"})
		f.must(err)
		if err = f.s.MayRun(running.Attempt); errors.Is(err, work.ErrHalted) != (decision == "hold") || err != nil && decision == "release" {
			t.Fatal(decision, err)
		}
	}
}

// An order can start once what it needs is on main, whether or not anybody has
// judged it. What is accepted stays so: if a new decision about its design could
// shut it again, whatever is built on it would wait for a version nobody has.
func TestOrderStartsWhenWhatItNeedsIsOnMain(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	reader := f.plan(f.read, "read", "", "T", "I")
	f.must(f.s.AssignPlanning(f.edit))
	plan, ref := f.plan(f.edit, "edit", "", "E", "G"), work.StageRef{Stage: "read", Revision: f.read.Output}
	before := f.order(plan, "E", ref)
	f.waits("E", before, work.NeedsTicket, "Title T", work.ErrDependency)
	f.land(f.start("T", f.order(reader, "T")).Attempt, "")
	f.waits("E", before, work.NeedsTicket, "Title I", work.ErrDependency) // Nobody has ordered it yet.
	f.land(f.start("I", f.order(reader, "I")).Attempt, "")
	f.waits("E", "", "", "", nil)
	f.land(f.start("E", before).Attempt, "")

	_, err := f.s.Assess(f.coordinator, work.StageAssessment{StageRef: ref, IntegratedVersion: "main-I", Evidence: "shown"}, work.Coverage{Version: "main-I", Publications: map[string]string{"T": "main-T", "I": "main-I"}})
	f.must(err)
	returned := f.review(f.read, f.read.Release, "return")
	f.must(f.s.ReturnDesign(returned))
	raw, err := f.p.Revision(f.read.Output)
	f.must(err)
	var design work.FunctionalDesign
	f.must(json.Unmarshal([]byte(raw), &design))
	design.Design = "read differently"
	next, err := f.s.OfferFunctional(project.Session{Home: f.p.Manager.Home, ID: "designer"}, design)
	f.must(err)
	replacing := work.PlanningRequest{Job: next.PlanningJob, Output: next.Output}
	replacing.Release = f.review(replacing, "", "release")
	f.must(f.s.AssignPlanning(replacing))
	f.plan(replacing, "read", "", "N")
	f.start("G", f.order(plan, "G", ref))
}
