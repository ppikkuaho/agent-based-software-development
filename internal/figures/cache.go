package figures

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"gui2/internal/sessions"
)

// Why a call did not find in the cache what the call before it had sent. If
// several stand between the two, the first of them counts.
var causes = []string{"compaction", "own shortening of the context", "a turn that ended with an error", "a wait longer than the cache lives", notKnown}

// lostFrom is how many tokens fewer than sent before make a loss.
const lostFrom = 20_000

// carried is what the calls of a role had with them, with a row for each call
// and for each loss.
type carried struct {
	role                  string
	in                    float64
	cached, sizes, losses []row
}

// carriedBy also gives what is missing: in both figures, and in that of the cache.
func (f facts) carriedBy() (roles []carried, missing, ofCache []string) {
	unreported, unknownLife := 0, 0
	for _, h := range f.heard {
		i := slices.IndexFunc(roles, func(c carried) bool { return c.role == h.role })
		if i < 0 {
			i, roles = len(roles), append(roles, carried{role: h.role})
		}
		c := &roles[i]
		c.losses = append(c.losses, lossesIn(h.events)...)
		for _, e := range h.events {
			if e.Kind != sessions.Called {
				continue
			}
			t := e.Call.Tokens
			if t == nil {
				unreported++
				continue
			}
			c.in += float64(t.Input)
			c.cached = append(c.cached, row{value: float64(t.Cached)})
			c.sizes = append(c.sizes, row{value: float64(t.Input) / 1000})
			if t.Apart == nil {
				unknownLife++
			}
		}
	}
	missing = slices.Clone(f.lost)
	if unreported > 0 {
		missing = append(missing, fmt.Sprintf("the tokens of %d calls, which the service did not report", unreported))
	}
	if unknownLife > 0 {
		ofCache = []string{fmt.Sprintf("for how long the cache keeps what %d calls wrote to it, so it counts as an hour", unknownLife)}
	}
	return roles, missing, ofCache
}

func cache(f facts) Figure {
	r := Figure{Number: 7, Name: "Cache",
		Definition: "Share of the tokens in that came from the cache. A loss: a call that finds at least 20,000 tokens fewer there than the call before it had sent. " +
			"Its cause is what stands between the two: compaction, own shortening of the context, a turn that ended with an error, a wait longer than the cache lives, otherwise \"not known\". By role."}
	roles, missing, ofCache := f.carriedBy()
	r.Missing = append(missing, ofCache...)
	for _, c := range roles {
		r.values = append(r.values,
			value{c.role + ", share from the cache", c.cached, func(rows []row, few bool) string {
				if few {
					return ""
				}
				return sumBy(func([]row) float64 { return c.in })(rows, few)
			}},
			value{c.role + ", losses", c.losses, byCause})
	}
	return r
}

// lossesIn has a row for each loss of a conversation, with the index of its cause.
func lossesIn(events []sessions.Event) (losses []row) {
	var sent int64     // by the latest call with known tokens
	var used time.Time // the cache lives from its latest use, also by a refresh
	life := time.Hour
	between := len(causes) - 1
	for _, e := range events {
		switch {
		case e.Kind == sessions.Compacted, e.Kind == sessions.Called && e.Call.Compaction:
			between = 0
		case e.Kind == sessions.Shortened:
			between = min(between, 1)
		case e.Kind == sessions.TurnEnded && e.Failed:
			between = min(between, 2)
		}
		if e.Call == nil {
			continue
		}
		start := cmp.Or(e.Call.Sent, e.At)
		if !used.IsZero() && start.Sub(used) > life {
			between = min(between, 3)
		}
		used = start
		t := e.Call.Tokens
		if e.Kind != sessions.Called || t == nil {
			continue
		}
		if sent-t.Cached >= lostFrom {
			losses = append(losses, row{value: float64(between)})
		}
		sent, between = t.Input, len(causes)-1
		switch w := t.Apart; {
		case w == nil:
			life = time.Hour
		case w.FiveMinutes > w.Hour:
			life = 5 * time.Minute
		case w.Hour > 0: // else it wrote nothing, and what is there lives as before
			life = time.Hour
		}
	}
	return losses
}

func byCause(rows []row, _ bool) string {
	var text []string
	for i, cause := range causes {
		n := 0
		for _, r := range rows {
			if int(r.value) == i {
				n++
			}
		}
		if n > 0 || cause == notKnown {
			text = append(text, fmt.Sprintf("%s %d", cause, n))
		}
	}
	return strings.Join(text, ", ")
}

func contextSize(f facts) Figure {
	r := Figure{Number: 8, Name: "Context",
		Definition: "Tokens in for each model call: the middle and the highest. By role."}
	var roles []carried
	roles, r.Missing, _ = f.carriedBy()
	for _, c := range roles {
		r.values = append(r.values, value{c.role, c.sizes, func(rows []row, _ bool) string {
			text := middle("thousand")(rows, true)
			if len(rows) > 0 {
				text += fmt.Sprintf(", the highest %.1f thousand", slices.MaxFunc(rows, func(a, b row) int { return cmp.Compare(a.value, b.value) }).value)
			}
			return text
		}})
	}
	return r
}
