package figures

import (
	"fmt"
	"slices"
	"time"

	"gui2/internal/work"
)

func planning(f facts) Figure {
	r := Figure{Number: 12, Name: "Planning",
		Definition: "Hours of free places: allowed implementers less tickets at work, while production was not paused and planned work was open. " +
			"Expected against real size: lines that come plus lines that go in the merge, without tests."}
	since := f.changes[0].When // Work writes the first with the table.
	known := func([]row) float64 {
		if f.now.After(since) {
			return 1
		}
		return 0
	}
	r.Missing = append(r.Missing, "pauses and places before "+since.Local().Format("2006-01-02 15:04")+", so the free places leave out that time")

	var sizes []row
	unexpected := 0
	for _, t := range f.Tickets {
		i := slices.IndexFunc(f.Merges, func(m work.MergeHistory) bool { return m.Ticket == t.Ticket && m.Outcome == work.Merged })
		switch {
		case !t.Merged:
		case t.ExpectedLines == nil || *t.ExpectedLines == 0: // Nothing is so many times as large as 0.
			unexpected++
		case i < 0:
			r.Missing = append(r.Missing, "the merge of "+t.Title)
		default:
			lines := 0
			err := f.changed(f.Merges[i].Main, func(name string, changed int) {
				if !notCounted.MatchString(name) { // as in the size of the components
					lines += changed
				}
			})
			if err != nil {
				r.Missing = append(r.Missing, fmt.Sprintf("the real size of %s: %v", t.Title, err))
				continue
			}
			sizes = append(sizes, ofTicket(t, float64(lines)/float64(*t.ExpectedLines)))
		}
	}
	if unexpected > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("the expected size of %d merged tickets", unexpected))
	}
	r.values = []value{
		{"hours of free places, a case is a time without a break", freePlaces(f), sumBy(known)},
		{"real size", sizes, middle("times the expected")},
	}
	return r
}

// freePlaces has the hours of each time in which there were any, those of
// several places added up.
func freePlaces(f facts) (free []row) {
	var held []work.Span
	for _, t := range f.Tickets {
		for _, a := range t.Attempts {
			// A change keeps its place until it is on main.
			handedIn := t.Completed
			if handedIn.IsZero() {
				handedIn = a.Submitted
			}
			held = append(held, work.Span{From: a.Started, To: earliest(f.now, handedIn, a.Taken, t.Withdrawn)})
		}
	}
	times := []time.Time{f.now}
	for _, c := range f.changes {
		times = append(times, c.When)
	}
	for _, s := range slices.Concat(held, f.open) {
		times = append(times, s.From, s.To)
	}
	times = slices.DeleteFunc(times, func(t time.Time) bool { return t.Before(f.changes[0].When) || t.After(f.now) })
	slices.SortFunc(times, time.Time.Compare)
	var last time.Time // when the latest row ended
	for i := 1; i < len(times); i++ {
		from, to := times[i-1], times[i]
		at := func(spans []work.Span) (n int) {
			for _, s := range spans {
				if !s.From.After(from) && (s.To.IsZero() || s.To.After(from)) {
					n++
				}
			}
			return n
		}
		var now work.ProductionChange
		for _, c := range f.changes {
			if !c.When.After(from) {
				now = c
			}
		}
		places := now.Slots - at(held)
		if now.Paused || places <= 0 || at(f.open) == 0 || from.Equal(to) {
			continue
		}
		if !from.Equal(last) {
			free = append(free, row{})
		}
		free[len(free)-1].value += float64(places) * to.Sub(from).Hours()
		last = to
	}
	return free
}

// earliest leaves out what has not happened.
func earliest(end time.Time, others ...time.Time) time.Time {
	for _, t := range others {
		if !t.IsZero() && t.Before(end) {
			end = t
		}
	}
	return end
}
