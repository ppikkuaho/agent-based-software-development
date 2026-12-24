package work_test

import (
	"testing"
	"time"

	"gui2/internal/work"
)

// Protects: a ticket is open work from its first plan, not only from its order,
// and is none any more once it has an implementer or no plan has it. Otherwise
// empty places are laid to the planner's account wrongly, or not at all.
func TestOpenWork(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 4))
	open := func(want int) {
		t.Helper()
		spans, err := f.s.OpenWork()
		f.must(err)
		n := 0
		for _, s := range spans {
			if s.From.IsZero() || s.From.After(time.Now()) {
				t.Error("open since", s.From)
			}
			if s.To.IsZero() {
				n++
			}
		}
		if n != want {
			t.Errorf("%d open, want %d: %v", n, want, spans)
		}
	}
	open(0)
	first := f.plan(f.read, "read", "", "T", "I", "X")
	open(3)
	second := f.plan(f.read, "read", first, "T", "I")
	open(2)
	a := f.start("T", f.order(second, "T"))
	open(1)
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "T", Reason: "another one"}, true))
	open(2)
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: a.Ticket, Reason: "for good"}, false))
	open(1)
	_, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: "D", Title: "Direct", Reason: "small", Acceptance: "done", Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	f.must(err)
	open(2)
}

// The manager hears that everything is finished once for each answer of
// Finished. If a mere change of the assignment gave another one, the user would
// hear of new work as finished before anybody began it.
func TestFinishedNamesTheAssignmentOfWhatWasFinishedLast(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	inv, err := work.Inspect(f.p)
	f.must(err)
	inForce := inv.Entry.AssignmentRevision
	finished := func(assignment string, closed int) {
		t.Helper()
		if got, n, err := f.s.Finished(); err != nil || got != assignment || n != closed {
			t.Fatal(got, n, err, "want", assignment, closed)
		}
	}
	change := func(text string) string {
		t.Helper()
		ref, err := f.p.Retain(text)
		f.must(err)
		_, err = f.s.ChangeAssignment(f.p.Manager, work.AssignmentChange{AssignmentRevision: ref, Previous: inForce, Decision: text})
		f.must(err)
		inForce = ref
		return ref
	}
	first := inForce
	a := f.start("T", f.order(f.plan(f.read, "read", "", "T"), "T"))
	f.land(a.Attempt)
	f.must(f.accept(f.read, "read", "T"))
	finished(first, 1)
	change("other words")
	second := change("more work")
	finished(first, 1)
	d, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: "D", Title: "Direct", Reason: "small", Acceptance: "done", Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	f.must(err)
	f.land(f.start("D", d.Revision).Attempt)
	finished(second, 1)
	change("still more work")
	finished(second, 1)
}
