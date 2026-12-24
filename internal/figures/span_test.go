package figures

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Protects: two steps or versions are compared by their spans. What came before
// or after must not count for one, what cannot be told for a span must not look
// as if it could, and what lies before must still explain what is in it.
func TestSpan(t *testing.T) {
	at := func(h float64) time.Time {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(h * float64(time.Hour)))
	}
	price := 2.0
	f := facts{now: at(30), changes: []work.ProductionChange{{When: at(0)}}, open: []work.Span{{From: at(0)}}, typed: []time.Time{at(9), at(11)}}
	f.changed = func(_, _ string, file func(string, int)) error { file("a.go", 10); return nil }
	f.main = func(func(string, []byte)) error { t.Error("the present state was asked for"); return nil }
	f.turns = []work.Span{{From: at(5), To: at(12)}, {From: at(19), To: at(25)}} // The first goes on into the span, the second out of it.

	// Each call after the first loses what the one before had sent. The span is from 10 to 20.
	h := heard{role: work.Manager, session: "m"}
	for _, when := range []float64{8, 9.9, 10, 15, 20} {
		tokens := &sessions.Tokens{Input: 50_000, Apart: &sessions.Writes{Hour: 1}}
		h.events = append(h.events, sessions.Event{Kind: sessions.Called, At: at(when), Call: &sessions.Call{Sent: at(when), Tokens: tokens}})
		f.calls = append(f.calls, call{at: at(when), role: work.Manager, model: "m", tokens: tokens, price: &price})
	}
	f.heard = []heard{h}
	f.Conversations = []work.Conversation{{Party: work.Party{Role: work.CodeReview}, Session: &project.Session{ID: "before"}}}

	lines := uint(10)
	for _, k := range []struct {
		name                       string
		started, submitted, merged float64
	}{{"before", 1, 2, 9}, {"refused before", 6, 8, 11}, {"right", 12, 13, 14}, {"after", 12, 13, 20}} {
		f.Tickets = append(f.Tickets, work.TicketHistory{Ticket: k.name, Merged: true, Completed: at(k.merged), ExpectedLines: &lines,
			Orders:   []work.OrderVersion{{Recorded: at(k.started)}},
			Attempts: []work.AttemptHistory{{Number: 1, Started: at(k.started), Submitted: at(k.submitted)}}})
		if k.name == "refused before" {
			f.Merges = append(f.Merges, work.MergeHistory{Ticket: k.name, Attempt: 1, Submitted: at(7), Ended: at(7.5),
				MergeAnswer: work.MergeAnswer{Outcome: work.NotMerged, Seconds: map[string]float64{"go": 9}, Failed: []work.FailedCheck{{Check: "go", Last: "--- FAIL"}}}})
		}
		f.Merges = append(f.Merges, work.MergeHistory{Ticket: k.name, Attempt: 1, Submitted: at(k.submitted), Ended: at(k.merged),
			MergeAnswer: work.MergeAnswer{Outcome: work.Merged, Seconds: map[string]float64{"go": 60}}})
	}

	f.cut(at(10), at(20))
	var got []string
	numbers := []int{}
	for _, r := range f.figures() {
		numbers = append(numbers, r.Number)
		got = append(got, r.Values(nil)...)
		if r.Number == 2 && !strings.Contains(strings.Join(r.Missing, "\n"), "at work for long") {
			t.Errorf("%q", r.Missing)
		}
	}
	if !slices.Equal(numbers, []int{1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12}) {
		t.Errorf("figures %v", numbers)
	}
	for _, want := range []string{
		"all calls: $4.00, for each call $2.00 (cases: 2)",
		"order to main: the middle 210.0 min (cases: 2)",                // 6 to 11, 12 to 14
		"start to the first submission: the middle 60.0 min (cases: 2)", // the refused one at 7
		"for each hour not paused with work open: over 10.0 hours of the clock (cases: 2)",
		"for each hour that an implementer had a ticket: over 9.0 hours of the clock (cases: 2)", // 10 to 11, 12 to 20
		"merged with the first submission: (cases: 2)",
		"check go: the middle 60.0 s, 0.03 hours in all (cases: 2)",
		"check go, failed: 0 (cases: 2)",
		"manager, losses: a wait longer than the cache lives 1, not known 1 (cases: 2)", // the call before the first is at 9.9
		"manager: the middle 50.0 thousand, the highest 50.0 thousand (cases: 2)",
		"texts typed to the manager: (cases: 1)",
		"hours in which no agent had a turn, a case is a time without a break: 7.00, of 10.00 in which work was open and no pause was on (cases: 1)",
		"real size: the middle 1.0 times the expected (cases: 2)",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q", want)
		}
	}
	all := strings.Join(got, "\n")
	for _, no := range []string{"for each merged ticket", "accepted stage", "led to a correction", "false alarm"} {
		if strings.Contains(all, no) {
			t.Errorf("%q is there", no)
		}
	}
	if t.Failed() {
		t.Log(all)
	}
}
