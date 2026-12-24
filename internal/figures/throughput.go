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
		Definition: "Merged tickets for each hour in which production was not paused and work was open; and for each hour that an implementer had a ticket."}
	since := f.changes[0].When          // Work writes the first with the table.
	var open, held, clock time.Duration // clock without the pauses, while anybody had a ticket
	for _, s := range f.stretches() {
		d := s.to.Sub(s.from)
		held += time.Duration(s.held) * d // Several implementers at once count several times.
		if s.paused {
			continue
		}
		if s.held > 0 {
			clock += d
		}
		if s.held+s.open > 0 && !s.from.Before(since) {
			open += d
		}
	}
	var merged, later []row
	for _, t := range f.Tickets {
		if t.Merged {
			merged = append(merged, ofTicket(t, 1))
			if !t.Completed.Before(since) {
				later = append(later, ofTicket(t, 1))
			}
		}
	}
	r.values = []value{
		{"for each hour not paused with work open", later, perHour(open, open)},
		{"for each hour that an implementer had a ticket", merged, perHour(held, clock)},
	}
	if n := len(merged) - len(later); n > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("when production was paused before %s, so the first value leaves out that time and the %d tickets merged in it, and the hours of the clock of the second can have pauses from then",
			since.Local().Format("2006-01-02 15:04"), n))
	}
	return r
}
