package work_test

import (
	"testing"

	"gui2/internal/work"
)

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
