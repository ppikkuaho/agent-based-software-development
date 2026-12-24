package work_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A wrong or early order must not need an agent to be stopped. If it started
// all the same, or its name were used up, taking it back would be worth nothing.
func TestAnOrderIsTakenBackBeforeItStarts(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	plan := f.plan(f.read, "read", "", "T", "U T")
	back := func(actor project.Session, refused string) {
		t.Helper()
		err := f.s.TakeBack(actor, work.Ended{Ticket: "T", Reason: "too early"})
		if (err != nil) != (refused != "") || err != nil && !strings.Contains(err.Error(), refused) {
			t.Fatalf("got %v, want %q", err, refused)
		}
	}
	line := func(want ...string) work.Supply {
		t.Helper()
		var got []string
		o := ask(t, f.p, (*work.Store).Orders)
		for _, order := range o.Orders {
			got = append(got, order.Ticket)
		}
		if !slices.Equal(got, want) || !slices.Equal(o.Unordered, []string{"Title U"}) {
			t.Fatal("in line", got, "want", want, "without an order", o.Unordered)
		}
		supply, err := f.s.Ready(nil)
		f.must(err)
		return supply
	}
	back(f.p.Manager, "has no order")
	revision := ""
	for _, actor := range []project.Session{f.p.Manager, f.coordinator, f.planner} {
		detail := work.TicketDetail{Ticket: "T", Previous: revision, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"}
		order, err := f.s.Detail(f.planner, detail)
		f.must(err)
		revision = order.Revision
		if again, err := f.s.Detail(f.planner, detail); err != nil || again != order {
			t.Fatal("a repeat got", again, err)
		}
		if supply := line("T"); len(supply.Ready) != 1 {
			t.Fatal("a new version is not in line", supply)
		}
		back(project.Session{Home: f.p.Manager.Home, ID: "somebody"}, work.ErrAuthority.Error())
		back(actor, "")
		back(actor, "taken back")
		supply := line()
		if d, err := f.s.Demand(supply, 4); err != nil || d == nil || !slices.Equal(d.Unordered, []string{"U"}) {
			t.Fatal("the planner is asked for", d, err)
		}
		// The same text again has no effect, so it gets no receipt. Without
		// Previous it is the text of the first version, however many followed.
		for _, detail.Previous = range []string{detail.Previous, ""} {
			if _, err = f.s.Detail(f.planner, detail); err == nil || !strings.Contains(err.Error(), "taken back") || !strings.Contains(err.Error(), revision) {
				t.Fatal("recorded again without effect", err)
			}
		}
		// Whoever read the line before gets no claim either.
		if _, err = f.s.Take("T", revision); !errors.Is(err, work.ErrStale) || !strings.Contains(err.Error(), "taken back") {
			t.Fatal("started all the same", err)
		}
	}
	order, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: "T", Previous: revision, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	f.must(err)
	started := f.start("T", order.Revision)
	back(f.p.Manager, "gui2 plan withdraw ends it, gui2 plan reassign")
	f.land(started.Attempt)
	back(f.p.Manager, "is merged")
	f.start("U", f.order(plan, "U"))
	// The key figures count the time since the first version, and give a reason
	// for a wait only while an order was in line.
	h := ask(t, f.p, (*work.Store).History)
	if o := h.Tickets[0].Orders; len(o) != 4 || !o[0].Ended.After(o[0].Recorded) || o[0].Ended.After(o[1].Recorded) || !o[3].Ended.IsZero() || o[3].Recorded != h.Tickets[0].Ordered {
		t.Fatalf("versions of the order: %+v", o)
	}
	if o := h.Tickets[1].Orders; len(o) != 1 || !slices.Equal(o[0].Requires, []string{"T"}) {
		t.Fatalf("what the order waits for: %+v", o)
	}
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "U", Reason: "wrong"}, false))
	if err = f.s.TakeBack(f.p.Manager, work.Ended{Ticket: "U", Reason: "wrong"}); err == nil || !strings.Contains(err.Error(), "was withdrawn") {
		t.Fatal(err)
	}
}
