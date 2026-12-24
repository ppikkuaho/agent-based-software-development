package work_test

import (
	"strings"
	"testing"

	"gui2/internal/work"
)

// Protects: an order starts by itself after tickets that no plan can name for
// it, and never waits for a name that cannot get to main. The other tests know
// only what a plan or a stage requires.
func TestOrderWaitsForNamedTickets(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 9))
	direct := func(ticket string, after ...string) (string, error) {
		r, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: ticket, Title: "Title " + ticket, Reason: "r", Acceptance: "a", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v", RequiresTickets: after})
		return r.Revision, err
	}
	refused := func(name, why string) {
		t.Helper()
		if _, err := direct("N", name); err == nil || !strings.Contains(err.Error(), `"`+name+`" `+why) {
			t.Fatal(name, err)
		}
	}
	starts := func(want ...string) {
		t.Helper()
		ready, err := f.s.Ready(nil)
		f.must(err)
		var got []string
		for _, r := range ready.Ready {
			got = append(got, r.Ticket)
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatal("starts", got, "want", want)
		}
	}

	// Without a design, and what it waits for has not started.
	first, err := direct("A")
	f.must(err)
	second, err := direct("B", "A", "A")
	f.must(err)
	f.waits("B", second, work.NeedsTicket, "Title A", work.ErrDependency)
	starts("A")
	f.land(f.start("A", first).Attempt)
	starts("B")
	f.start("B", second)

	// A planned ticket waits for one that the plan has left out since it started.
	one := f.plan(f.read, "read", "", "T", "Q")
	old := f.start("T", f.order(one, "T"))
	two := f.plan(f.read, "read", one, "P Q", "Q")
	f.land(f.start("Q", f.order(two, "Q")).Attempt)
	r, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: "P", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v", RequiresTickets: []string{"T", "Q"}})
	f.must(err)
	f.waits("P", r.Revision, work.NeedsTicket, "Title T", work.ErrDependency)
	starts()
	f.land(old.Attempt)
	starts("P")

	refused("typo", "has no order")
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "B", Reason: "not needed"}, false))
	refused("B", "was withdrawn")
	_, err = direct("C")
	f.must(err)
	f.must(f.s.TakeBack(f.planner, work.Ended{Ticket: "C", Reason: "later"}))
	refused("C", "has no order in line")
	finding := work.FindingDecision{FindingRef: work.FindingRef{Report: f.report(starting(t, f.s, work.CodeReview)[0].Review, "reviewer", work.Finding{Condition: "c", Evidence: "e", Consequence: "q"}), Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"}
	decided, err := f.s.DecideFinding(f.coordinator, finding)
	f.must(err)
	_, err = f.s.IssueFix(f.coordinator, work.FixRequest{Decision: decided.Revision, Ticket: "F", Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	f.must(err)
	_, err = direct("M", "F") // ordered, not started
	f.must(err)
	finding.Previous, finding.Disposition, finding.ClosingCondition = decided.Revision, "dismiss", ""
	_, err = f.s.DecideFinding(f.coordinator, finding)
	f.must(err)
	refused("F", "is a correction that a new decision stopped")
	_, err = direct("N", "A") // merged
	f.must(err)
}
