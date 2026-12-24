package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/work"
)

// The coordinator decides what comes next, whoever ordered it. If its list held
// up others or were passed over, urgent work would wait behind older work.
func TestCoordinatorSetsTheLine(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	d := work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	r, err := f.s.Detail(f.planner, d)
	f.must(err)
	f.land(f.start("D", r.Revision).Attempt)
	report := f.report(starting(t, f.s, work.CodeReview)[0].Review, "reviewer", work.Finding{Condition: "c", Evidence: "e", Consequence: "q"})
	decided, err := f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"})
	f.must(err)

	plan := f.plan(f.read, "read", "", "A", "B", "C A")
	a := f.order(plan, "A")
	f.order(plan, "B")
	f.order(plan, "C")
	_, err = f.s.IssueFix(f.coordinator, work.FixRequest{Decision: decided.Revision, Ticket: "F", Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)

	// line has everything that waits, and next is the one that starts.
	line := func(next string, want ...string) {
		t.Helper()
		var got []string
		for _, o := range ask(t, f.p, (*work.Store).Orders).Orders {
			got = append(got, o.Ticket)
		}
		ready, err := f.s.Ready(nil)
		f.must(err)
		if !slices.Equal(got, want) || len(ready.Ready) != 1 || ready.Ready[0].Ticket != next {
			t.Fatal("line", got, "want", want, "starts", ready.Ready, "want", next)
		}
	}
	line("A", "A", "B", "C", "F")
	if _, err = f.s.First(f.p.Manager, []string{"B"}); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("somebody else set the line", err)
	}
	_, err = f.s.First(f.coordinator, []string{"B"})
	f.must(err)
	line("B", "B", "A", "C", "F")
	said, err := f.s.First(f.coordinator, []string{"C", "typo", "F", "D", "A"})
	f.must(err)
	if !slices.Equal(said.NoOrder, []string{"typo"}) || len(said.Orders) != 4 || said.Orders[0].Ticket != "C" || said.Orders[0].Needs != work.NeedsTicket {
		t.Fatalf("%+v", said)
	}
	line("F", "C", "F", "A", "B")
	f.land(f.start("A", a).Attempt)
	line("C", "C", "F", "B")

	// The page says since when orders wait for a number, whichever is first.
	f.must(f.s.SetAllowance(f.p.Manager, "none", 0))
	orders := ask(t, f.p, (*work.Store).Orders).Orders
	if open := ask(t, f.p, (*work.Store).Decisions); len(open) != 1 || open[0].Kind != work.Unstaffed || open[0].Since != orders[2].Ordered {
		t.Fatal(open, orders)
	}
}
