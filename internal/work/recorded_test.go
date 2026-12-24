package work_test

import (
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: what a conversation records is found under its own name, at that
// time. What is missing here is counted as a turn without a result, and looks
// like any other.
func TestRecorded(t *testing.T) {
	f := producing(t)
	count := func(by string, since time.Time) (n int) {
		t.Helper()
		all, err := f.s.Recorded()
		f.must(err)
		for _, at := range all[by] {
			if !at.Before(since) && !at.After(time.Now()) {
				n++
			}
		}
		return n
	}
	for by, want := range map[string]int{
		f.p.Manager.ID: 5, // the entry, and a review of each of two assignments and two designs
		"architect":    2,
		"editor":       1,
		"coordinator":  0,
	} {
		if got := count(by, time.Time{}); got != want {
			t.Errorf("%s recorded %d, want %d", by, got, want)
		}
	}
	does := func(by string, act func() error) {
		t.Helper()
		since := time.Now()
		f.must(act())
		if got := count(by, since); got != 1 {
			t.Errorf("%s recorded %d", by, got)
		}
	}
	does(f.p.Manager.ID, func() error { return f.s.SetAllowance(f.p.Manager, "fixture", 4) })
	var plan, order string
	does("planner", func() error { plan = f.plan(f.read, "read", "", "T"); return nil })
	does("planner", func() error { order = f.order(plan, "T"); return nil })
	does("architect", func() error {
		_, err := f.s.Detail(project.Session{Home: f.p.Manager.Home, ID: "architect"}, work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
		return err
	})
	since := time.Now()
	f.must(f.s.Exhausted(f.planner, "all ordered"))
	if got := count("planner", since); got != 0 {
		t.Error("the answer that nothing more can be prepared is a result")
	}
	does("coordinator", func() error { _, err := f.s.First(f.coordinator, []string{"T"}); return err })
	does("coordinator", func() error { _, err := f.s.Send(f.coordinator, "planner", 0, "Thanks."); return err })
	a := f.start("T", order)
	does("worker", func() error {
		_, err := f.s.Submit(work.Merge{Attempt: a.Attempt, Who: "worker", Revision: "commit", Files: "notes"})
		return err
	})
	does("coordinator", func() error { return f.s.End(f.coordinator, work.Ended{Ticket: "T", Reason: "for good"}, false) })
}
