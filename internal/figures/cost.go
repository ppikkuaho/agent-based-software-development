package figures

import (
	"fmt"
	"slices"

	"gui2/internal/work"
)

func number(n int) together { return sumBy(func([]row) float64 { return float64(n) }) }

func init() { add(1, cost) }

func cost(f facts) Figure {
	r := Figure{Name: "Work per cost", divides: true, Missing: f.notInCosts(),
		Definition: "List price of all model calls, divided by merged tickets, and by accepted stages. For a single ticket: the calls of its implementers only. By role and by model."}
	if f.whole != nil {
		r.Definition = "List price of all model calls in the span, and of one call. By role and by model."
		r.Missing = append(r.Missing, "the cost for each merged ticket or accepted stage, because what was merged in the span was paid for in part before it")
		r.divides = false
		r.values = f.costsBy(func(rows []row, few bool) string {
			return fmt.Sprintf("$%s, for each call $%s", number(1)(rows, few), number(len(rows))(rows, few))
		})
		return r
	}
	accepted := 0
	for _, s := range f.Stages {
		if !s.Judged.IsZero() {
			accepted++
		}
	}
	spent := map[string]float64{}
	for _, c := range f.calls {
		if c.price != nil {
			spent[c.ticket] += *c.price
		}
	}
	merged := 0
	var tickets []row
	for _, t := range f.Tickets {
		if t.Merged {
			merged++
			if !f.partly[t.Ticket] {
				tickets = append(tickets, ofTicket(t, spent[t.Ticket]))
			}
		}
	}
	dollars := func(rows []row, few bool) string {
		return fmt.Sprintf("$%s, for each merged ticket $%s, for each accepted stage $%s",
			number(1)(rows, few), number(merged)(rows, few), number(accepted)(rows, few))
	}
	r.values = f.costsBy(dollars)
	r.ofTickets = []value{{"US dollars for each merged ticket, its implementers only", tickets, sumBy(func(rows []row) float64 { return float64(len(rows)) })}}
	r.Missing = append(r.Missing, "what the other roles cost for one ticket, as their long conversations belong to no single ticket. --by divides only what the implementers of merged tickets cost")
	if n := merged - len(tickets); n > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("all that the implementers of %d merged tickets cost, so --by leaves these out", n))
	}
	return r
}

func (f facts) costsBy(put together) []value {
	return slices.Concat(
		f.costs(func(call) string { return "all calls" }, put),
		f.costs(func(c call) string { return c.role }, put),
		f.costs(func(c call) string { return c.model }, put))
}

func init() { add(10, steering) }

func steering(f facts) Figure {
	r := Figure{Name: "Steering and building", Missing: f.notInCosts(),
		Definition: "Three shares of the cost: steering (manager, coordinator, planner, architect), building (designers, implementers), checking (reviews, test engineer)."}
	var whole float64
	for _, c := range f.calls {
		if c.price != nil {
			whole += *c.price
		}
	}
	r.values = f.costs(func(c call) string { return purpose(c.role) + ", share of the cost" }, partOf(whole))
	return r
}

func purpose(role string) string {
	switch role {
	case work.Manager, work.Coordinator, work.Planner, work.Architect:
		return "steering"
	case work.Designer, work.Proposer, work.Implementer:
		return "building"
	case work.FunctionalQA, work.CodeReview, "test engineer":
		return "checking"
	}
	panic("no purpose for the role " + role)
}
