package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/sessions"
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
}
