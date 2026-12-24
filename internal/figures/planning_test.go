package figures

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/work"
)

// Protects: a place counts as empty only while production was not paused, those
// that planned work could have had are told apart, and what was not recorded is said and is not 0. A wrong number
// here would look like bad planning.
func TestPlanning(t *testing.T) {
	at := func(h float64) time.Time {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(h * float64(time.Hour)))
	}
	places := func(n int) *int { return &n }
	f := facts{now: at(10), changes: []work.ProductionChange{{When: at(2), Slots: places(2)}, {When: at(4), Slots: places(2), Paused: true}, {When: at(5), Slots: places(3)}, {When: at(9), Slots: places(1)}},
		// Planned until 7 and again from 8.5. Two at once are no more than one.
		open: []work.Span{{From: at(0), To: at(7)}, {From: at(3), To: at(6)}, {From: at(8.5)}},
		changed: func(version, _ string, file func(string, int)) error {
			if version == "lost" {
				return errors.New("no such version")
			}
			file("a.go", 20)
			file("b.py", 10)
			file("docs/a.md", 8)
			file("a_test.go", 500)
			return nil
		}}
	ten, none := uint(10), uint(0)
	add := func(name, main string, expected *uint, attempts ...work.AttemptHistory) *work.TicketHistory {
		f.Tickets = append(f.Tickets, work.TicketHistory{Ticket: name, Title: name, Merged: main != "", ExpectedLines: expected, Attempts: attempts})
		if main != "" {
			f.Merges = append(f.Merges, work.MergeHistory{Ticket: name, MergeAnswer: work.MergeAnswer{Outcome: work.NotMerged, Main: "lost"}},
				work.MergeHistory{Ticket: name, MergeAnswer: work.MergeAnswer{Outcome: work.Merged, Main: main}})
		}
		return &f.Tickets[len(f.Tickets)-1]
	}
	// The place is held until 3 and not only until the change was handed in.
	add("A", "main", &ten, work.AttemptHistory{Started: at(1), Submitted: at(2.5)}).Completed = at(3)
	add("B", "", &ten, work.AttemptHistory{Started: at(5), Taken: at(6)}, work.AttemptHistory{Started: at(6)}).Withdrawn = at(8)
	add("C", "main", nil)
	add("D", "main", &none)
	add("E", "lost", &ten)
	add("F", "", &ten, work.AttemptHistory{Started: at(9)})

	r := planning(f)
	// 2 to 3: 1 place, 3 to 4: 2, 5 to 8: 2, 8 to 9: 3. Nothing was planned from 7 to 8.5.
	want := []string{"hours of free places, a case is a time without a break: 12.00 (cases: 2)", "of them while planned work was open: 8.50 (cases: 3)", "real size: the middle 3.8 times the expected (cases: 1)"}
	if got := r.Values([]string{"kind"}); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if m := strings.Join(r.Missing, "\n"); len(r.Missing) != 3 || !strings.Contains(m, "of E: no such version") || !strings.Contains(m, "of 2 merged") || !strings.Contains(m, "places before") {
		t.Error(m)
	}
	f.now = at(1) // The records are from a build that kept no pauses.
	if got := planning(f).Values(nil)[0]; !strings.Contains(got, notKnown) {
		t.Error(got)
	}
}
