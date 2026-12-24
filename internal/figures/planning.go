package figures

import (
	"fmt"
	"slices"
	"time"

	"gui2/internal/work"
)

func init() { add(12, planning) }

func planning(f facts) Figure {
	r := Figure{Name: "Planning",
		Definition: "Hours of free places: allowed implementers less tickets at work, while production was not paused; and how many of them while planned work was open. " +
			"Expected against real size: lines that come plus lines that go in its own merge, without tests."}
	since := f.changes[0].When // Work writes the first with the table.
	known := func([]row) float64 {
		if f.now.After(since) {
			return 1
		}
		return 0
	}
	if f.from.Before(since) {
		r.Missing = append(r.Missing, "pauses and places before "+since.Local().Format("2006-01-02 15:04")+", so the free places leave out that time")
	}

	var sizes []row
	unexpected, merges := 0, f.all().Merges
	for _, t := range f.Tickets {
		i := slices.IndexFunc(merges, func(m work.MergeHistory) bool { return m.Ticket == t.Ticket && m.Outcome == work.Merged })
		switch {
		case !t.Merged:
		case t.ExpectedLines == nil || *t.ExpectedLines == 0: // Nothing is so many times as large as 0.
			unexpected++
		case i < 0:
			r.Missing = append(r.Missing, "the merge of "+t.Title)
		default:
			lines := 0
			err := f.changed(merges[i].Main, merges[i].Commit, func(name string, changed int) {
				if !tests.MatchString(name) {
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
	free := func(s stretch) bool { return s.free > 0 }
	r.values = []value{
		{"hours of free places, a case is a time without a break", f.freePlaces(free), sumBy(known)},
		{"of them while planned work was open", f.freePlaces(func(s stretch) bool { return free(s) && s.open > 0 }), sumBy(known)},
		{"real size", sizes, middle("times the expected")},
	}
	return r
}

// stretch is a time in which nothing of this changed.
type stretch struct {
	from, to         time.Time
	paused           bool
	held, open, free int // tickets at work, planned ones, and places while not paused
}

// stretches are in order and without a gap, from the first record until now, or
// those of the span.
func (f facts) stretches() (result []stretch) {
	var held []work.Span
	for _, t := range f.all().Tickets {
		for _, a := range t.Attempts {
			held = append(held, work.Span{From: a.Started, To: f.placeLeft(t, a)})
		}
	}
	times := []time.Time{f.from, f.now}
	for _, c := range f.changes {
		times = append(times, c.When)
	}
	for _, s := range slices.Concat(held, f.open) {
		times = append(times, s.From, s.To)
	}
	times = slices.DeleteFunc(times, func(t time.Time) bool { return t.IsZero() || t.Before(f.from) || t.After(f.now) })
	slices.SortFunc(times, time.Time.Compare)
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
		s := stretch{from: from, to: to, paused: now.Paused, held: at(held), open: at(f.open)}
		if now.Slots != nil && !now.Paused {
			s.free = max(0, *now.Slots-s.held)
		}
		if to.After(from) {
			result = append(result, s)
		}
	}
	return result
}

// freePlaces has the hours of each time in which it was so, those of several
// places added up.
func (f facts) freePlaces(so func(stretch) bool) (rows []row) {
	var last time.Time // when the latest row ended
	for _, s := range f.stretches() {
		if !so(s) {
			continue
		}
		if !s.from.Equal(last) {
			rows = append(rows, row{})
		}
		rows[len(rows)-1].value += float64(s.free) * s.to.Sub(s.from).Hours()
		last = s.to
	}
	return rows
}
