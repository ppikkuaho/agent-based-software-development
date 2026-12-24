package figures

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: help from outside and standstill are neither invented nor hidden. A
// wrong number here would say that production goes on by itself when it does not.
func TestIndependence(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(h float64) time.Time { return start.Add(time.Duration(h * float64(time.Hour))) }
	home := t.TempDir()
	conversation := func(id, role string, lines ...string) work.Conversation {
		log := filepath.Join(home, "sessions", id, "log")
		if err := os.MkdirAll(log, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(log, "journal.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return work.Conversation{Party: work.Party{Role: role}, Session: &project.Session{Home: home, ID: id}}
	}
	line := func(h float64, kind, more string) string {
		return fmt.Sprintf(`{"ts":%d,"kind":%q%s}`, at(h).Unix(), kind, more)
	}
	user := func(h float64, text string) string {
		return line(h, "user", fmt.Sprintf(`,"images":0,"text":%q`, text))
	}
	manager := conversation("m", work.Manager,
		user(1, "Please begin."), line(3, "finish", ""),
		user(4, "[Agent message from planner · message 1]\nDone."), line(4.5, "finish", ""))
	f := facts{now: at(14),
		// Nothing is known before 2, and there is a pause from 8 to 9. From 11 to
		// 12 a ticket is at work and none is planned.
		changes: []work.ProductionChange{{When: at(2)}, {When: at(8), Paused: true}, {When: at(9)}},
		open:    []work.Span{{From: at(0), To: at(11)}, {From: at(3), To: at(6)}, {From: at(13)}},
		History: work.History{
			Conversations: []work.Conversation{
				conversation("i", work.Implementer, user(4.25, "An order"), line(5, "model_call", `,"model":"m"`), // cut off
					user(7, "Go on"), line(7.5, "finish", "")),
				conversation("r", work.CodeReview, user(13.5, "An order"), line(13.75, "model_call", `,"model":"m"`)), // goes on
				conversation("e", work.TestEngineer),
				{Party: work.Party{Role: work.Implementer}}},
			Tickets: []work.TicketHistory{{Ticket: "early", Merged: true}, {Ticket: "a", Merged: true},
				{Ticket: "b", Attempts: []work.AttemptHistory{{Started: at(11), Taken: at(12)}}}},
			Merges: []work.MergeHistory{
				{Who: work.Outside, Submitted: at(6), MergeAnswer: work.MergeAnswer{Outcome: work.Merged}}, // by whomever, in an earlier build
				{Who: "e", Submitted: at(7), MergeAnswer: work.MergeAnswer{Outcome: work.Merged}},
				{Who: work.Outside, Submitted: at(8), MergeAnswer: work.MergeAnswer{Outcome: work.Merged}},
				{Ticket: "a", MergeAnswer: work.MergeAnswer{Outcome: work.Merged}},
				{Who: work.Outside, MergeAnswer: work.MergeAnswer{Outcome: work.NotMerged}},
				{Who: work.Outside, MergeAnswer: work.MergeAnswer{Outcome: work.StillWaits}}}}}
	lock := filepath.Join(home, "sessions", "r", ".state")
	if err := os.MkdirAll(lock, 0700); err != nil {
		t.Fatal(err)
	}
	held, err := project.Lock(filepath.Join(lock, "session.lock"))
	if err != nil || held == nil {
		t.Fatal(held, err)
	}
	defer held.Close()
	f.readCalls(*manager.Session)

	r := independence(f)
	// 3 to 4, 5 to 7, 7.5 to 8, 9 to 12, 13 to 13.5; of 2 to 8, 9 to 12 and 13 to 14.
	want := []string{"commits put on main from outside: (cases: 1)",
		"changes on main that came from no ticket, and by whom: 1 from outside, 1 from test-engineer (cases: 2)", "texts typed to the manager: (cases: 1)",
		"hours in which no agent had a turn, a case is a time without a break: 7.00, of 10.00 in which work was open and no pause was on (cases: 5)"}
	if got := r.Values([]string{"kind"}); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	missing := strings.Join(r.Missing, "\n")
	for _, m := range []string{"had to step in or wanted to", "leave no trace", "from outside until", "whether 1 commits", "pauses before", "when 1 turns ended", "never confirmed"} {
		if !strings.Contains(missing, m) {
			t.Errorf("%q is not in\n%s", m, missing)
		}
	}
	f.Merges = f.Merges[:1] // Only an earlier build has submitted.
	if got := independence(f).Values(nil); !strings.Contains(got[0], notKnown) || !strings.Contains(got[1], notKnown) {
		t.Error(got)
	}
	f.now = at(1) // The records are from a build that kept no pauses.
	if got := independence(f).Values(nil)[3]; !strings.Contains(got, notKnown) {
		t.Error(got)
	}
}
