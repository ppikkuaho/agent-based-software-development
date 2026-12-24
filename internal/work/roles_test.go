package work_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// The software hands released designs to planners without anyone choosing. The
// oldest goes to the planner that every project has, and each other one to its
// own. A planner must get one at a time, not again after a new release, and not
// be asked for orders it cannot get. This one has two, as from an earlier build.
func TestPlannerGetsOneDesignAtATime(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first := func() {
		t.Helper()
		_, err := s.Assign() // Nobody is there to be given one.
		must(err)
		if due := starting(t, s, work.Planning); len(due) != 2 || due[0].Job != work.Planner || due[0].Planning != read ||
			!strings.HasPrefix(due[1].Job, "planner-") || due[1].Planning != edit {
			t.Fatal("not a planner for each, with the oldest release for the first", due)
		}
	}
	assign := func(want ...work.PlanningRequest) {
		t.Helper()
		_, err := s.Assign()
		must(err)
		var got []work.PlanningRequest
		for _, f := range starting(t, s, work.Planning) {
			got = append(got, f.Planning)
		}
		if !slices.Equal(got, want) {
			t.Fatal("to start", got, "want", want)
		}
	}
	owes := func(want ...work.Owed) {
		t.Helper()
		all, err := s.Owed()
		must(err)
		var got []work.Owed
		for _, o := range all {
			if o.Kind == work.Planning {
				got = append(got, o)
			}
		}
		if len(got) != len(want) {
			t.Fatal("owed", got, "want", want)
		}
		for i := range got {
			if got[i].Subject != want[i].Subject || got[i].Decision != want[i].Decision || got[i].Reason != want[i].Reason {
				t.Fatal("owed", got[i], "want", want[i])
			}
		}
	}
	first()
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	launch, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.NotStarted(launch, "exec failed"))
	first()
	launch, err = s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, planner))
	assign(edit)
	owes(work.Owed{Subject: read.Output}) // Its first prompt had this one.
	if err = s.AssignPlanning(work.Planner, edit); !errors.Is(err, work.ErrReserved) {
		t.Fatal("second design before the first plan", err)
	}
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	receipt, err := s.RecordPlan(planner, reader)
	must(err)
	owes()
	must(s.Pause(p.Manager, true))
	if err = s.AssignPlanning(work.Planner, edit); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	editor := work.ImplementationPlan{PlanningRequest: edit, Sequence: "edit", Parallel: "none", Verification: "edit text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Edit", Description: "Edit text", Size: "small", Requires: []string{"T"}}}}
	if _, err = s.RecordPlan(planner, editor); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("plan for an unassigned design", err)
	}
	assign(edit)
	must(s.AssignPlanning(work.Planner, edit))
	assign()
	if err = s.AssignPlanning(work.Planner, edit); !errors.Is(err, work.ErrReserved) {
		t.Fatal("assigned twice", err)
	}
	owes(work.Owed{Subject: edit.Output, Decision: edit.Release})
	_, err = s.RecordPlan(planner, editor)
	must(err)
	owes()

	hold, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: read.Release, Decision: "hold", Reason: "clarify", Evidence: "line breaks"})
	must(err)
	assign()
	owes()
	if err = s.AssignPlanning(work.Planner, read); !errors.Is(err, work.ErrStale) {
		t.Fatal("assigned a held design", err)
	}
	again, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	assign()
	owes()
	if replay, err := s.RecordPlan(planner, reader); err != nil || replay != receipt {
		t.Fatal(replay, err)
	}

	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	want := func(needed bool) string {
		t.Helper()
		d, err := s.Demand(work.Supply{})
		must(err)
		if (d != nil) != needed || (needed && (d.Slots != 1 || !slices.Equal(d.Unordered, []string{"T", "U"}) || d.Planner != planner)) {
			t.Fatal(needed, d)
		}
		if d == nil {
			return ""
		}
		return d.Fact
	}
	fact := want(true)
	if want(true) != fact {
		t.Fatal("asked again without an answer")
	}
	// With more implementers than orders, places stand empty.
	for _, c := range [][3]int{{2, 3, 1}, {2, 4, 0}, {8, 7, 1}, {8, 8, 0}} {
		must(s.SetAllowance(p.Manager, "fixture allowance", c[0]))
		d, err := s.Demand(work.Supply{More: c[1]})
		must(err)
		if (d != nil) != (c[2] > 0) || d != nil && (d.Slots != c[0] || d.More != c[2]) {
			t.Fatal("implementers, ready, wanted:", c, d)
		}
	}
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	if err = s.Exhausted(p.Manager, "none"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	must(s.Exhausted(planner, "the reader interface comes first"))
	want(false)
	editor.Previous = inv.PlannerAssignments[1].Plan.Revision
	editor.Tickets[0].Description = "Edit text and line ends"
	_, err = s.RecordPlan(planner, editor)
	must(err)
	if want(true) == fact {
		t.Fatal("the same question after an answer")
	}

	// An order counts as prepared only while it can be claimed, and the planner
	// is asked only for what it can prepare now.
	supply := func(ready, stale, unordered []string) {
		t.Helper()
		got, err := s.Ready(nil)
		must(err)
		var names []string
		for _, r := range got.Ready {
			names = append(names, r.Ticket)
		}
		d, err := s.Demand(got)
		must(err)
		if d == nil {
			t.Fatal("nothing asked for")
		}
		if !slices.Equal(names, ready) || !slices.Equal(got.Stale, stale) || !slices.Equal(d.Unordered, unordered) {
			t.Fatal("ready", names, "stale", got.Stale, "asked for", d.Unordered)
		}
	}
	plan := inv.PlannerAssignments[0].Plan.Revision
	order := work.TicketDetail{Ticket: "T", Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"}
	_, err = s.Detail(planner, order)
	must(err)
	supply([]string{"T"}, nil, []string{"U"})
	hold, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: again.Ref, Decision: "hold", Reason: "clarify", Evidence: "line breaks"})
	must(err)
	supply(nil, []string{"T"}, []string{"U"})
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	supply([]string{"T"}, nil, []string{"U"})
}

// A release that lost its architecture cannot be planned. It must not stand in
// front of one that can, or the first planner never starts.
func TestStaleReleaseIsNotDue(t *testing.T) {
	p, s, _, edit := planningPair(t)
	inv, err := work.Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	view := inv.Architecture
	if _, err = s.ReviewComparison(p.Manager, work.Comparison{Revision: view.Offer.Revision, Assignment: "reader", Previous: view.Reviews["reader"].Ref, Decision: "hold", Reason: "question", Evidence: "asked"}); err != nil {
		t.Fatal(err)
	}
	if due := starting(t, s, work.Planning); len(due) != 1 || due[0].Planning != edit {
		t.Fatal(due)
	}
}

// The planner said that it can prepare no more. Asking it at every merge costs
// a turn for nothing, and not asking when it can go on leaves the project idle.
func TestPlannerIsAskedAgainWhenWhatItWaitsForHasCome(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 4))
	plan := f.plan(f.read, "read", "", "other", "named", "gone", "last", "T")
	started := map[string]work.Target{}
	for _, id := range []string{"other", "named", "gone", "last"} {
		started[id] = f.start(id, f.order(plan, id))
	}
	told := map[string]bool{}
	asked := func(want bool, when string) {
		t.Helper()
		d, err := f.s.Demand(work.Supply{})
		f.must(err)
		if (d != nil) != want {
			t.Fatal(when, "asked:", d)
		}
		if d != nil {
			if told[d.Fact] {
				t.Fatal(when, "under a name that was told already")
			}
			told[d.Fact] = true
			_, err = f.s.Tell(f.planner, d.Fact, "more")
			f.must(err)
		}
	}
	refused := func(name, how string) {
		t.Helper()
		if err := f.s.Exhausted(f.planner, "waits", "no ticket yet", name); err == nil || !strings.Contains(err.Error(), name+" is already "+how) {
			t.Fatal(err)
		}
	}
	exhausted := func(names ...string) {
		t.Helper()
		f.must(f.s.Exhausted(f.planner, "waits", names...))
		asked(false, "after its word")
	}
	asked(true, "at first")
	exhausted("named", "gone", "no ticket yet")
	f.land(started["other"].Attempt)
	asked(false, "after another merge")
	f.land(started["named"].Attempt)
	asked(true, "after the merge of a named ticket")
	refused("named", "merged") // It came before the planner's word.
	exhausted("gone")
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "gone", Reason: "wrong"}, false))
	asked(true, "after the withdrawal of a named ticket")
	refused("gone", "withdrawn")
	exhausted()
	f.land(started["last"].Attempt)
	asked(false, "without names, after a merge")

	hold := f.review(f.read, f.read.Release, "hold")
	asked(false, "during a hold")
	release := f.review(f.read, hold, "release")
	asked(true, "after the release")
	hold = f.review(f.read, release, "hold")
	exhausted("no ticket yet") // Said during the hold.
	release = f.review(f.read, hold, "release")
	asked(true, "after the release, with names")
	release = f.review(f.read, f.review(f.read, release, "hold"), "release")
	asked(true, "after a hold before it answered")
	f.review(f.read, f.review(f.read, release, "hold"), "release")
	f.must(f.s.Exhausted(f.planner, "waits"))
	asked(true, "after a release between the request and its word")
	asked(false, "without news")
	exhausted()
	order := f.order(plan, "T")
	f.must(f.s.TakeBack(f.p.Manager, work.Ended{Ticket: "T", Reason: "early"}))
	asked(true, "after an order changed "+order)
}
