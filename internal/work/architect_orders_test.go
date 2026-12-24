package work_test

import (
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: the architect orders what has no design and nothing else, and such
// an order does not wake a planner that said it can prepare no more. It starts
// also before there is a planner.
func TestTheArchitectOrdersWithoutADesign(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 4))
	architect := project.Session{Home: f.p.Manager.Home, ID: "architect"}
	somebody := project.Session{Home: f.p.Manager.Home, ID: "somebody"}
	plan := f.plan(f.read, "read", "", "T", "U")
	order := f.order(plan, "T")
	direct := func(ticket, previous string) work.TicketDetail {
		return work.TicketDetail{Ticket: ticket, Previous: previous, Title: "Repair", Reason: "a fault", Acceptance: "it works", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	}
	record := func(actor project.Session, d work.TicketDetail) string {
		t.Helper()
		r, err := f.s.Detail(actor, d)
		f.must(err)
		return r.Revision
	}
	refused := func(err error) {
		t.Helper()
		if !errors.Is(err, work.ErrAuthority) {
			t.Fatal("not refused:", err)
		}
	}
	back := func(actor project.Session, ticket string) error {
		return f.s.TakeBack(actor, work.Ended{Ticket: ticket, Reason: "early"})
	}
	asked := func(want bool, when string) {
		t.Helper()
		if d, err := f.s.Demand(work.Supply{}); err != nil || (d != nil) != want {
			t.Fatal(when, "asked:", d, err)
		}
	}

	f.must(f.s.Exhausted(f.planner, "waits", "D"))
	asked(false, "after its word")
	first := record(architect, direct("D", ""))
	refused(back(somebody, "D"))
	f.must(back(architect, "D"))
	asked(false, "after an order without a design was taken back")
	_, err := f.s.Detail(somebody, direct("E", ""))
	refused(err)
	started := f.start("D", record(architect, direct("D", first)))
	record(f.planner, direct("P", "")) // The planner still can.
	f.must(back(architect, "P"))
	asked(false, "after orders without a design")
	f.land(started.Attempt)
	asked(true, "after the merge of the ticket that it named")

	_, err = f.s.Detail(architect, work.TicketDetail{Ticket: "U", Plans: []string{plan}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	refused(err)
	for _, ticket := range []string{"T", "U"} { // The plan would be found, and T has this very order.
		_, err = f.s.Detail(architect, work.TicketDetail{Ticket: ticket, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
		refused(err)
	}
	refused(back(architect, "T"))
	f.plan(f.read, "read", plan, "U") // T is no longer planned, but its order is still the planner's.
	_, err = f.s.Detail(architect, direct("T", order))
	refused(err)

	p, s, architect, _, _, _, _, _ := offeredDesign(t) // No planner has started.
	f.must(s.SetAllowance(p.Manager, "fixture", 4))
	early, err := s.Detail(architect, direct("D", ""))
	f.must(err)
	if ready, err := s.Ready(nil); err != nil || len(ready.Ready) != 1 || ready.Ready[0].Ticket != "D" {
		t.Fatal("before there is a planner:", ready, err)
	}
	_, err = s.Take("D", early.Revision)
	f.must(err)
}
