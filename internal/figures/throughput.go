package figures

import (
	"fmt"
	"time"

	"gui2/internal/work"
)

// placeLeft is when the implementer of an attempt no longer took a place, as
// Work counts it, or now. A submitted change keeps it until it is on main.
func (f facts) placeLeft(t work.TicketHistory, a work.AttemptHistory) time.Time {
	end := f.now
	for _, e := range []time.Time{a.Observed, t.Completed, a.Taken, t.Withdrawn} {
		if !e.IsZero() && e.Before(end) {
			end = e
		}
	}
	return end
}

func init() { add(3, throughput) }

func throughput(f facts) Figure {
	r := Figure{Name: "Throughput",
		Definition: "Merged tickets for each hour in which production was not paused; and for each hour that an implementer had a ticket."}
	var open, held time.Duration
	for i, c := range f.changes {
		end := f.now
		if i+1 < len(f.changes) {
			end = f.changes[i+1].When
		}
		if !c.Paused {
			open += max(0, end.Sub(c.When))
		}
	}
	since := f.changes[0].When // Work writes the first with the table.
	var merged, later []row
	for _, t := range f.Tickets {
		if t.Merged {
			merged = append(merged, ofTicket(t, 1))
			if !t.Completed.Before(since) {
				later = append(later, ofTicket(t, 1))
			}
		}
		for _, a := range t.Attempts {
			// Several implementers at once count several times.
			held += max(0, f.placeLeft(t, a).Sub(a.Started))
		}
	}
	hours := func(d time.Duration) together {
		return sumBy(func([]row) float64 { return d.Hours() })
	}
	r.values = []value{
		{"for each hour not paused", later, hours(open)},
		{"for each hour that an implementer had a ticket", merged, hours(held)},
	}
	if n := len(merged) - len(later); n > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("when production was paused before %s, so the first value leaves out that time and the %d tickets merged in it",
			since.Local().Format("2006-01-02 15:04"), n))
	}
	return r
}
