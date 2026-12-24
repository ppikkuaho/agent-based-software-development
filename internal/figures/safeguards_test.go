package figures

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Protects: a check, long test or review is kept or dropped by these numbers.
// One that did not run, a conflict, or a failure that was right must not count
// against it, and what the records do not have must be said.
func TestSafeguards(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 1, 1, 0, min, 0, 0, time.UTC) }
	var f facts
	try := func(commit, outcome string, seconds map[string]float64, failed ...string) {
		m := work.MergeHistory{Ticket: "new", Attempt: 1, Submitted: at(0), MergeAnswer: work.MergeAnswer{Outcome: outcome, Commit: commit, Seconds: seconds}}
		for _, name := range failed {
			m.Failed = append(m.Failed, work.FailedCheck{Check: name})
		}
		f.Merges = append(f.Merges, m)
	}
	both := map[string]float64{"go": 20, "use": 4}
	try("flaky", work.NotMerged, both, "go")
	try("flaky", work.Merged, map[string]float64{"go": 40}) // use had passed for the same files
	try("half", work.NotMerged, both, "go", "use")
	try("half", work.NotMerged, both, "use") // only go passed unchanged
	try("wrong", work.NotMerged, both, "go")
	try("right", work.Merged, both)
	try("conflict", work.NotMerged, nil)
	try("main fails", work.StillWaits, map[string]float64{"go": 20}, "go", "use") // use was known to fail there and did not run
	f.Tickets = []work.TicketHistory{
		{Ticket: "old", Attempts: []work.AttemptHistory{{Number: 1, Submitted: at(0)}, {Number: 2, Submitted: at(0)}, {Number: 3}}},
		{Ticket: "new", Attempts: []work.AttemptHistory{{Number: 1, Submitted: at(0)}}},
	}
	f.trials = []trial{{"story", work.Pass, 6 * time.Minute, at(0)}, {"story", work.Fail, 12 * time.Minute, at(0)}, {"disk", work.Unknown, time.Minute, at(0)}}

	review := func(kind string, findings int) {
		v := work.ReviewHistory{Kind: kind, Started: at(0)}
		if findings >= 0 {
			v.Reported, v.Findings = at(12), &findings
		}
		f.Reviews = append(f.Reviews, v)
		f.Conversations = append(f.Conversations, work.Conversation{Party: work.Party{Role: kind}})
	}
	for _, n := range []int{0, 2, 0, 3, 0, -1} { // the last has no report yet
		review(work.CodeReview, n)
	}
	review(work.FunctionalQA, 0)
	f.Reviews = append(f.Reviews, work.ReviewHistory{Kind: work.FunctionalQA}) // not started
	for _, d := range []string{"dismiss", "correct", "defer", "", "close"} {
		f.Findings = append(f.Findings, work.FindingHistory{FindingProgress: work.FindingProgress{Review: work.CodeReview}, Disposition: d})
	}
	price, known := 1.5, &sessions.Tokens{Written: new(int64)}
	f.calls = []call{{role: work.CodeReview, price: &price, tokens: known}, {role: work.CodeReview, price: &price, tokens: known}, {role: work.Manager, price: &price, tokens: known}, {role: work.FunctionalQA}, {role: work.Manager}}

	r := safeguards(f)
	want := []string{
		"check go: the middle 20.0 s, the slowest tenth from 40.0 s, 0.04 hours in all (cases: 7)",
		"check go, failed: 4, 57% (cases: 7)",
		"check go, false alarms among its refusals: 2 (cases: 3)",
		"check use: the middle 4.0 s, the slowest tenth from 4.0 s, 0.01 hours in all (cases: 5)",
		"check use, failed: 2, 40% (cases: 5)",
		"check use, false alarms among its refusals: 0 (cases: 2)",
		"long test disk: the middle 1.0 min, 0.02 hours in all, 0 passed, 0 failed, 1 could not judge (cases: 1)",
		"long test story: the middle 9.0 min, 0.30 hours in all, 1 passed, 1 failed (cases: 2)",
		"functional-qa, from its start to its report: the middle 12.0 min, 0.20 hours in all (cases: 1)",
		"functional-qa, cost with its rechecks: not known (cases: 1)",
		"functional-qa, found something: 0 (cases: 1)",
		"functional-qa, false alarms among its findings: 0 (cases: 0)",
		"code-review, from its start to its report: the middle 12.0 min, the slowest tenth from 12.0 min, 1.00 hours in all (cases: 5)",
		"code-review, cost with its rechecks: $3.00, for each review $0.50 (cases: 6)",
		"code-review, found something: 2, 40% (cases: 5)",
		"code-review, false alarms among its findings: 1, 20% (cases: 5)",
	}
	if got := r.Values(nil); !slices.Equal(got, want) {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	missing := strings.Join(r.Missing, "\n")
	for _, m := range []string{"the tokens of 1 calls", "in money", "false alarms of long tests", "broke off", "the way to main before 2026-01-01", "for 2 submissions"} {
		if !strings.Contains(missing, m) {
			t.Errorf("%q is not in %q", m, missing)
		}
	}
}
