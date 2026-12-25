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
		if (d != nil) != needed || (needed && (d.Slots != 1 || !slices.Equal(d.Unordered, []string{"T"}) || d.Planner != planner)) {
			t.Fatal(needed, d)
		}
		if d == nil {
			return ""
		}
		return d.Fact
	}
	fact := want(true)
	if want(true) != fact {
		t.Fatal("the same list under another name")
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

	// An order counts as prepared only while it can be claimed. U waits for T,
	// and T is not asked for anew while its design is held.
	supply := func(ready ...string) {
		t.Helper()
		got, err := s.Ready(nil)
		must(err)
		var names []string
		for _, r := range got.Ready {
			names = append(names, r.Ticket)
		}
		if !slices.Equal(names, ready) {
			t.Fatal("ready", names)
		}
		want(false)
	}
	plan := inv.PlannerAssignments[0].Plan.Revision
	order := work.TicketDetail{Ticket: "T", Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"}
	_, err = s.Detail(planner, order)
	must(err)
	supply("T")
	hold, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: again.Ref, Decision: "hold", Reason: "clarify", Evidence: "line breaks"})
	must(err)
	supply()
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	supply("T")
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
