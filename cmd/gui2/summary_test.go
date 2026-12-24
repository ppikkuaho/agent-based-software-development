package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// A total without a word about what it lacks is taken for the whole. The tests
// of the readers show that a gap is reported, not that a sum passes it on.
func TestWhatIsMissingMarksItsTotal(t *testing.T) {
	whole := spent{Usage: sessions.Usage{Calls: 2, Input: 1234567, Cached: 1000, Output: 30}}
	gone := spent{problem: errors.New("gone")}
	unmeasured := spent{Usage: sessions.Usage{Calls: 1, Unmeasured: 1}}
	silent := spent{problem: sessions.ErrNoAnswer}
	for want, all := range map[string][]spent{
		"2|1,234,567|1,000|30": {whole, silent},
		"at least 2|at least 1,234,567|at least 1,000|at least 30": {whole, gone},
		"3|at least 1,234,567|at least 1,000|at least 30":          {whole, unmeasured},
		"at least 3|at least 1,234,567|at least 1,000|at least 30": {whole, unmeasured, gone},
		"missing|missing|missing|missing":                          {gone, silent},
		"none yet|||":                                              {silent},
	} {
		if got := usageRow("x", all)[1:]; !slices.Equal(got, strings.Split(want, "|")) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	runs := []development.Ran{{Outcome: "pass"}, {Outcome: "unavailable"}}
	if got := outcomes(runs); got != "2 runs: 1 passed, 0 failed, 1 without a verdict" {
		t.Error(got)
	}
	if got := outcomes(append(runs, development.Ran{Missing: "gone"})); got != "3 runs: at least 1 passed, at least 0 failed, at least 1 without a verdict; 1 missing a result" {
		t.Error(got)
	}
	// The records name a check of the queue by its run, by the part that failed,
	// or not at all.
	p := summaryPage{History: work.History{Tickets: []work.TicketHistory{{Merged: true, Attempts: []work.AttemptHistory{
		{Failure: "merge-conflict", Evidence: "merge conflict: a.go"},
		{Failure: "combined-check", Evidence: "run-part"},
		{Evidence: "run-landed"},
	}}}}}
	landed := development.Ran{Run: "run-landed", Queue: true, Outcome: "pass"}
	set := development.Ran{Run: "run-set", Queue: true, Outcome: "fail", Checks: []development.RanCheck{{Name: "go", Run: "run-part", Outcome: "fail"}}}
	link := development.Ran{Run: "run-set", Queue: true, Missing: "gone"}
	for _, c := range []struct {
		runs []development.Ran
		want string
		gone int
	}{
		{[]development.Ran{landed, set}, "2 runs: 1 passed, 1 failed", 0},
		{[]development.Ran{landed, link}, "2 runs: at least 1 passed", 1},
		{[]development.Ran{set}, "2 runs: at least 0 passed", 1},
		{nil, "2 runs: at least 0 passed", 2},
	} {
		var out strings.Builder
		p.runs = c.runs
		p.found(&out)
		if got := out.String(); !strings.Contains(got, c.want) || strings.Count(got, "Missing: Check before the merge, run-") != c.gone {
			t.Errorf("%d missing and %q expected in\n%s", c.gone, c.want, got)
		}
	}
}
