package figures

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Protects: a loss gets the cause that stands before it, and one without a
// cause is said to have none. From these somebody decides how long the cache
// lives and when a context is compacted, and a wrong cause looks like a right one.
func TestCacheAndContext(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(min float64) time.Time { return start.Add(time.Duration(min * float64(time.Minute))) }
	call := func(min float64, in, cached int64, apart *sessions.Writes) sessions.Event {
		return sessions.Event{Kind: sessions.Called, At: at(min + 20), Call: &sessions.Call{Sent: at(min), Tokens: &sessions.Tokens{Input: in, Cached: cached, Apart: apart}}}
	}
	five, hour, nothing := &sessions.Writes{FiveMinutes: 1}, &sessions.Writes{Hour: 1}, &sessions.Writes{}
	stands := func(kind sessions.EventKind) sessions.Event { return sessions.Event{Kind: kind} }
	failed := sessions.Event{Kind: sessions.TurnEnded, Failed: true}
	refresh := func(min float64) sessions.Event {
		return sessions.Event{Kind: sessions.Refreshed, At: at(min), Call: &sessions.Call{Tokens: &sessions.Tokens{Input: 50_000, Cached: 50_000}}}
	}
	summary := call(1, 50_000, 0, hour)
	summary.Call.Compaction = true
	first := func(apart *sessions.Writes) sessions.Event { return call(0, 50_000, 0, apart) }
	for name, c := range map[string]struct {
		events []sessions.Event
		want   []string
	}{
		"almost a loss":            {[]sessions.Event{first(hour), call(1, 50_000, 30_001, hour)}, nil},
		"a loss":                   {[]sessions.Event{first(hour), call(1, 50_000, 30_000, hour)}, []string{notKnown}},
		"a cause counts once":      {[]sessions.Event{first(hour), failed, call(1, 50_000, 50_000, hour), call(2, 50_000, 0, hour)}, []string{notKnown}},
		"a turn that ended well":   {[]sessions.Event{first(hour), stands(sessions.TurnEnded), call(1, 50_000, 0, hour)}, []string{notKnown}},
		"summary, then compacted":  {[]sessions.Event{first(hour), summary, stands(sessions.Compacted), call(2, 50_000, 0, hour)}, []string{causes[0], causes[0]}},
		"shortened":                {[]sessions.Event{first(hour), stands(sessions.Shortened), call(1, 50_000, 0, hour)}, []string{causes[1]}},
		"error":                    {[]sessions.Event{first(hour), failed, call(1, 50_000, 0, hour)}, []string{causes[2]}},
		"error and a long wait":    {[]sessions.Event{first(hour), failed, call(61, 50_000, 0, hour)}, []string{causes[2]}},
		"longer than an hour":      {[]sessions.Event{first(hour), call(61, 50_000, 0, hour)}, []string{causes[3]}},
		"shorter than an hour":     {[]sessions.Event{first(hour), call(59, 50_000, 0, five)}, []string{notKnown}},
		"longer than five minutes": {[]sessions.Event{first(five), call(6, 50_000, 0, hour)}, []string{causes[3]}},
		"life not known":           {[]sessions.Event{first(nil), call(6, 50_000, 0, five)}, []string{notKnown}},
		"wrote nothing itself":     {[]sessions.Event{first(five), call(1, 50_000, 50_000, nothing), call(7, 50_000, 0, five)}, []string{causes[3]}},
		"kept by a refresh":        {[]sessions.Event{first(five), refresh(4), call(8, 50_000, 0, five)}, []string{notKnown}},
		"tokens not reported":      {[]sessions.Event{first(hour), {Kind: sessions.Called, Call: &sessions.Call{Sent: at(1)}}, call(2, 50_000, 0, hour)}, []string{notKnown}},
	} {
		var got []string
		for _, r := range lossesIn(c.events) {
			got = append(got, causes[int(r.value)])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	f := facts{lost: []string{"a journal"}, heard: []heard{
		{role: work.Manager, events: []sessions.Event{first(hour), call(1, 100_000, 50_000, hour), call(2, 100_000, 100_000, nil)}},
		{role: work.Implementer, events: []sessions.Event{first(hour), refresh(1), call(2, 50_000, 50_000, hour), failed, call(3, 100_000, 0, hour)}},
		{role: work.Manager, events: []sessions.Event{call(0, 50_000, 0, nil), call(1, 200_000, 50_000, hour), {Kind: sessions.Called, Call: &sessions.Call{}}}},
		{role: work.Planner, events: nil},
	}}
	unreported := "the tokens of 1 calls, which the service did not report"
	for _, c := range []struct {
		r             Figure
		want, missing []string
	}{
		{cache(f), []string{
			"manager, share from the cache: 0.40 (cases: 5)",
			"manager, losses: not known 0 (cases: 0)",
			"implementer, share from the cache: (cases: 3)",
			"implementer, losses: a turn that ended with an error 1, not known 0 (cases: 1)",
			"planner, share from the cache: (cases: 0)",
			"planner, losses: not known 0 (cases: 0)",
		}, []string{"a journal", unreported, "for how long the cache keeps what 2 calls wrote to it, so it counts as an hour"}},
		{contextSize(f), []string{
			"manager: the middle 100.0 thousand, the highest 200.0 thousand (cases: 5)",
			"implementer: the middle 50.0 thousand, the highest 100.0 thousand (cases: 3)",
			"planner: not known (cases: 0)",
		}, []string{"a journal", unreported}},
	} {
		if got := c.r.Values(nil); !slices.Equal(got, c.want) || !slices.Equal(c.r.Missing, c.missing) {
			t.Errorf("got\n%s\n%q", strings.Join(got, "\n"), c.r.Missing)
		}
	}
}
