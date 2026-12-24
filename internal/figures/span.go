package figures

import (
	"slices"
	"time"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

// cut leaves the facts of a span of time, the end not included. What a figure
// has to look up outside of it, such as an earlier try of a ticket merged in it,
// it asks of all(). Without a beginning nothing is cut.
func (f *facts) cut(from, to time.Time) {
	if from.IsZero() {
		return
	}
	whole := *f
	f.whole, f.from, f.now = &whole, from, to // stretches cuts the hours
	f.Tickets = during(f, f.Tickets, func(t work.TicketHistory) time.Time { return t.Completed })
	f.Merges = during(f, f.Merges, func(m work.MergeHistory) time.Time { return m.Ended })
	f.Reviews = during(f, f.Reviews, func(r work.ReviewHistory) time.Time { return r.Reported })
	f.trials = during(f, f.trials, func(t trial) time.Time { return t.ended })
	f.calls = during(f, f.calls, func(c call) time.Time { return c.at })
	f.typed = during(f, f.typed, func(at time.Time) time.Time { return at })
	f.cutOff = during(f, f.cutOff, func(at time.Time) time.Time { return at })
	f.heard = slices.Clone(f.heard)
	called := map[string]bool{} // the sessions with a call in the span
	for i := range f.heard {
		h := &f.heard[i]
		h.events = slices.DeleteFunc(slices.Clone(h.events), func(e sessions.Event) bool {
			called[h.session] = called[h.session] || e.Call != nil && f.in(e.At)
			return e.Call != nil && !f.in(e.At) // The others tell what became of a turn, which can end later.
		})
	}
	f.Conversations = slices.DeleteFunc(slices.Clone(f.Conversations), func(c work.Conversation) bool {
		return c.Session == nil || !called[c.Session.ID]
	})
}

func during[T any](f *facts, list []T, at func(T) time.Time) []T {
	return slices.DeleteFunc(slices.Clone(list), func(v T) bool { return !f.in(at(v)) })
}

func (f facts) in(at time.Time) bool {
	return f.whole == nil || !at.Before(f.from) && at.Before(f.now)
}

// all are the facts before the cut.
func (f facts) all() facts {
	if f.whole == nil {
		return f
	}
	return *f.whole
}
