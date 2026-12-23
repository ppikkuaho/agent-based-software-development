package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// The software hands released designs to the planner without anyone choosing.
// It must give it one at a time, ask for a comparison after a new release, not
// take an old plan for that answer, and not ask for orders it cannot get.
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
		if due := starting(t, s, work.Planning); len(due) != 1 || due[0].Planning != read {
			t.Fatal("the planner starts with the oldest release", due)
		}
	}
	assign := func() {
		t.Helper()
		due, err := s.Assign()
		must(err)
		if slices.ContainsFunc(due, func(f work.FirstStart) bool { return f.Kind == work.Planning }) {
			t.Fatal("a second planner", due)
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
	launch, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.NotStarted(launch, "exec failed"))
	first()
	launch, err = s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, planner))
	assign()
	owes(work.Owed{Subject: read.Output}) // Its first prompt had this one.
	if err = s.AssignPlanning(edit); !errors.Is(err, work.ErrReserved) {
		t.Fatal("second design before the first plan", err)
	}
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	receipt, err := s.RecordPlan(planner, reader)
	must(err)
	owes()
	must(s.Pause(p.Manager, true))
	if err = s.AssignPlanning(edit); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	editor := work.ImplementationPlan{PlanningRequest: edit, Sequence: "edit", Parallel: "none", Verification: "edit text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Edit", Description: "Edit text", Size: "small", Requires: []string{"T"}}}}
	if _, err = s.RecordPlan(planner, editor); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("plan for an unassigned design", err)
	}
	assign()
	if err = s.AssignPlanning(edit); !errors.Is(err, work.ErrReserved) {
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
	if err = s.AssignPlanning(read); !errors.Is(err, work.ErrStale) {
		t.Fatal("assigned a held design", err)
	}
	again, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	next := read
	next.Release = again.Ref
	assign()
	owes(work.Owed{Subject: read.Output, Decision: next.Release, Reason: receipt.Revision})
	if replay, err := s.RecordPlan(planner, reader); err != nil || replay != receipt {
		t.Fatal(replay, err)
	}
	owes(work.Owed{Subject: read.Output, Decision: next.Release, Reason: receipt.Revision})
	reader.PlanningRequest, reader.Previous = next, receipt.Revision
	_, err = s.RecordPlan(planner, reader)
	must(err)
	assign()
	owes()

	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, *inv.Entry, "fixture allowance", 1))
	want := func(needed bool) string {
		t.Helper()
		d, err := s.Demand(work.Supply{}, 4)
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
		d, err := s.Demand(got, 4)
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
	prepared, err := s.Detail(planner, order)
	must(err)
	supply([]string{"T"}, nil, []string{"U"})
	hold, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: next.Release, Decision: "hold", Reason: "clarify", Evidence: "line breaks"})
	must(err)
	supply(nil, []string{"T"}, []string{"U"})
	again, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	reader.Release, reader.Previous = again.Ref, plan
	must(s.AssignPlanning(reader.PlanningRequest))
	same, err := s.RecordPlan(planner, reader)
	must(err)
	supply(nil, []string{"T"}, []string{"T", "U"})
	order.Plans, order.Previous = []string{same.Revision}, prepared.Revision
	_, err = s.Detail(planner, order)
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
