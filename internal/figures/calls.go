package figures

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// call is a row for each time that a model used tokens, also for a refresh of
// the cache.
type call struct {
	at           time.Time
	role, ticket string           // the ticket of an implementer, else empty
	model        string           // empty if not known
	tokens       *sessions.Tokens // nil if the service did not report them
	price        *float64         // in US dollars, nil without tokens or if the list does not have the model
}

// heard is what happened in one conversation, in order.
type heard struct {
	role    string
	session string // empty if its start was never confirmed
	events  []sessions.Event
}

// prices are Anthropic's list prices in US dollars for a million tokens, read
// on December 24, 2026: https://platform.claude.com/docs/en/about-claude/pricing
var prices = []struct {
	model                                 string
	upTo                                  int64 // tokens in; 0 is any number
	in, cached, written5m, written1h, out float64
}{
	{"claude-opus-5-6", 0, 4, .20, 5, 8, 20},
	{"claude-sonnet-5-6", 0, 2, .10, 2.50, 4, 10},
	{"claude-haiku-5-5", 100_000, .10, .01, .125, .20, .50},
	{"claude-haiku-5-5", 0, .50, .05, .625, 1, 2.50},
}

// price is nil if the list does not have the model. What was written
// counts as kept for an hour if the journal does not say for how long.
func price(model string, t sessions.Tokens) *float64 {
	for _, p := range prices {
		if p.model == model && (p.upTo == 0 || t.Input <= p.upTo) {
			var w sessions.Writes
			if t.Apart != nil {
				w = *t.Apart
			} else if t.Written != nil {
				w.Hour = *t.Written
			}
			v := (float64(t.Input-t.Cached-w.FiveMinutes-w.Hour)*p.in + float64(t.Cached)*p.cached +
				float64(w.FiveMinutes)*p.written5m + float64(w.Hour)*p.written1h + float64(t.Output)*p.out) / 1e6
			return &v
		}
	}
	return nil
}

// readCalls reads every conversation's journal.
func (f *facts) readCalls(manager project.Session) {
	f.models, f.partly = map[string]string{}, map[string]bool{}
	lost, unreadable := map[string]int{}, 0
	for _, c := range append([]work.Conversation{{Party: work.Party{Role: work.Manager}, Session: &manager}}, f.Conversations...) {
		var j sessions.Journal
		err := errors.New("its start was never confirmed")
		if c.Session != nil {
			j, err = sessions.ReadJournal(*c.Session)
		}
		if err != nil && !errors.Is(err, sessions.ErrNoAnswer) {
			lost[err.Error()]++
			f.partly[c.Ticket] = true
		}
		unreadable += j.Unreadable
		if c.Role == work.Manager {
			f.typed = j.Typed
		}
		h := heard{role: c.Role, events: j.Events}
		if c.Session != nil {
			f.addTurns(*c.Session, j)
			h.session = c.Session.ID
		}
		f.heard = append(f.heard, h)
		model := ""
		for _, e := range j.Events {
			if e.Call == nil {
				continue
			}
			if e.Kind == sessions.Called { // A refresh is for the model of the call before it.
				model = e.Call.Model
			}
			row := call{at: e.At, role: c.Role, ticket: c.Ticket, model: model, tokens: e.Call.Tokens}
			if row.tokens != nil {
				row.price = price(model, *row.tokens)
			}
			f.calls = append(f.calls, row)
			if row.price == nil {
				f.partly[c.Ticket] = true
			}
		}
		if j.Unreadable > 0 {
			f.partly[c.Ticket] = true
		}
		if _, later := f.models[c.Ticket]; !later { // What a second implementer did counts for the model of the first.
			f.models[c.Ticket] = model
		}
	}
	for why, n := range lost {
		f.lost = append(f.lost, fmt.Sprintf("the calls of %d conversations: %s", n, why))
	}
	slices.Sort(f.lost)
	if unreadable > 0 {
		f.lost = append(f.lost, fmt.Sprintf("%d lines of journals that cannot be read and may have been calls", unreadable))
	}
}

// costs has a value for each part of the calls that have a price.
func (f facts) costs(part func(call) string, put together) (values []value) {
	for _, c := range f.calls {
		if c.price == nil {
			continue
		}
		i := slices.IndexFunc(values, func(v value) bool { return v.name == part(c) })
		if i < 0 {
			i, values = len(values), append(values, value{name: part(c), put: put})
		}
		values[i].rows = append(values[i].rows, row{value: *c.price})
	}
	return values
}

// notInCosts says what is missing in every sum of prices.
func (f facts) notInCosts() []string {
	type sum struct{ calls, in, cached, out int64 }
	without := map[string]sum{}
	unreported, written := 0, 0
	for _, c := range f.calls {
		switch t := c.tokens; {
		case t == nil:
			unreported++
		case c.price == nil:
			s := without[c.model]
			without[c.model] = sum{s.calls + 1, s.in + t.Input, s.cached + t.Cached, s.out + t.Output}
		case t.Apart == nil && (t.Written == nil || *t.Written > 0):
			written++
		}
	}
	missing := slices.Clone(f.lost)
	for _, m := range slices.Sorted(maps.Keys(without)) {
		s := without[m]
		missing = append(missing, fmt.Sprintf("the price of the model %s, so its %d calls are left out: %d tokens in, of these %d from the cache, and %d out",
			cmp.Or(m, notKnown), s.calls, s.in, s.cached, s.out))
	}
	if unreported > 0 {
		missing = append(missing, fmt.Sprintf("the tokens of %d calls, which the service did not report", unreported))
	}
	if written > 0 {
		missing = append(missing, fmt.Sprintf("for how long the cache keeps what %d calls wrote to it, so they have the price for an hour", written))
	}
	return missing
}
