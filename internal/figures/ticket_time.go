package figures

import (
	"fmt"
	"slices"
	"time"

	"gui2/internal/work"
)

const (
	forPlace    = "waited for a place"
	forTicket   = "waited for another ticket"
	duringPause = "waited during a pause"
	forUnknown  = "waited, reason not known"
)

func init() { add(2, ticketTime) }

func ticketTime(f facts) Figure {
	r := Figure{Name: "Time", divides: true,
		Definition: "From the order to main, in three parts that add up: order to start, start to the first submission, submission to main. The middle and the slowest tenth."}
	if f.whole != nil {
		r.Missing = append(r.Missing, "what was not finished in the span: only merged tickets are here, so what has been at work for long is missing")
	}
	names := []string{"order to main", "order to start", "start to the first submission", "submission to main", forPlace, forTicket, duringPause, forUnknown}
	rows := map[string][]row{}
	since := f.changes[0].When // Work writes the first with the table.
	incomplete, before := 0, 0
	for _, t := range f.Tickets {
		if !t.Merged {
			continue
		}
		submitted := f.firstSubmission(t)
		if len(t.Orders) == 0 || submitted.IsZero() || t.Completed.IsZero() {
			incomplete++
			continue
		}
		ordered, started := t.Orders[0].Recorded, t.Attempts[0].Started
		if ordered.Before(since) {
			before++
		}
		times := f.waited(t)
		times[names[0]] = t.Completed.Sub(ordered)
		times[names[1]] = started.Sub(ordered)
		times[names[2]] = submitted.Sub(started)
		times[names[3]] = t.Completed.Sub(submitted)
		for name, d := range times {
			rows[name] = append(rows[name], ofTicket(t, d.Minutes()))
		}
	}
	for _, name := range names {
		r.values = append(r.values, value{name, rows[name], middle("min")})
	}
	if incomplete > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("a time of %d merged tickets, which are left out", incomplete))
	}
	if before > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("pauses and the number of places before %s, so a wait for them until then has no known reason; %d of the tickets were ordered before",
			since.Local().Format("2006-01-02 15:04"), before))
	}
	return r
}

// firstSubmission also looks at the merges: a refused one leaves the attempt
// open, which then has the time of the next.
func (f facts) firstSubmission(t work.TicketHistory) time.Time {
	var times []time.Time
	for _, a := range t.Attempts {
		times = append(times, a.Submitted)
	}
	for _, m := range f.all().Merges {
		if m.Ticket == t.Ticket {
			times = append(times, m.Submitted)
		}
	}
	times = slices.DeleteFunc(times, time.Time.IsZero)
	if len(times) == 0 {
		return time.Time{}
	}
	return slices.MinFunc(times, time.Time.Compare)
}

// waited divides the time from the order to the start by its reasons.
func (f facts) waited(t work.TicketHistory) map[string]time.Duration {
	// Between two of these times no reason begins or ends.
	times := []time.Time{t.Attempts[0].Started}
	for _, c := range f.changes {
		times = append(times, c.When)
	}
	for _, o := range t.Orders {
		times = append(times, o.Recorded, o.Ended)
	}
	for _, other := range f.all().Tickets {
		times = append(times, other.Completed)
		for _, a := range other.Attempts {
			times = append(times, a.Started, f.placeLeft(other, a))
		}
	}
	times = slices.DeleteFunc(times, func(at time.Time) bool {
		return at.Before(t.Orders[0].Recorded) || at.After(t.Attempts[0].Started)
	})
	slices.SortFunc(times, time.Time.Compare)
	result := map[string]time.Duration{}
	for i, at := range times[1:] {
		if d := at.Sub(times[i]); d > 0 {
			result[f.reason(t, times[i])] += d
		}
	}
	return result
}

// reason is the one that a start is refused with, if several hold at once.
func (f facts) reason(t work.TicketHistory, at time.Time) string {
	var now work.ProductionChange // without Slots if not known
	for _, c := range f.changes {
		if !c.When.After(at) {
			now = c
		}
	}
	i := slices.IndexFunc(t.Orders, func(o work.OrderVersion) bool {
		return !o.Recorded.After(at) && (o.Ended.IsZero() || o.Ended.After(at))
	})
	used := 0
	for _, other := range f.all().Tickets {
		for _, a := range other.Attempts {
			if !a.Started.After(at) && f.placeLeft(other, a).After(at) {
				used++
			}
		}
	}
	switch {
	case i < 0: // taken back
		return forUnknown
	case now.Paused:
		return duringPause
	case f.needsTicket(t, t.Orders[i], at):
		return forTicket
	case now.Slots != nil && used >= *now.Slots:
		return forPlace
	}
	return forUnknown
}

func (f facts) needsTicket(t work.TicketHistory, o work.OrderVersion, at time.Time) bool {
	return slices.ContainsFunc(o.Requires, func(name string) bool {
		return !slices.ContainsFunc(f.all().Tickets, func(other work.TicketHistory) bool {
			return other.Ticket == name && other.Merged && !other.Completed.After(at)
		})
	}) || slices.ContainsFunc(f.all().Tickets, func(other work.TicketHistory) bool {
		// What a stage got after the start did not hold it up.
		return !other.Correction && other.Completed.After(at) && !other.Completed.After(t.Attempts[0].Started) &&
			slices.ContainsFunc(o.RequiresStages, func(s work.StageRef) bool { return slices.Contains(other.Stages, s) })
	})
}
