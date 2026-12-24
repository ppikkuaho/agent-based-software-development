package figures

import (
	"fmt"
	"slices"

	"gui2/internal/merging"
	"gui2/internal/work"
)

func init() { add(4, quality) }

func quality(f facts) Figure {
	r := Figure{Name: "Quality", divides: true,
		Definition: "Share of tickets that were merged with their first submission. Faults found afterwards: findings that led to a correction, for each merged ticket, by the model of the first implementer. Share of tickets that were given to a second implementer.",
		Missing:    []string{"faults that nobody has found"}}
	// What merged on its own has no refusal that judged it. If only main did not
	// pass, the submission waits and is not refused.
	refused := map[string]bool{}
	for _, m := range f.all().Merges {
		if m.Outcome == work.NotMerged && !merging.Unjudged(m.MergeAnswer) {
			refused[m.Ticket] = true
		}
	}
	faults, unknown := map[string]int{}, 0
	for _, x := range f.Findings {
		if !x.Corrected {
			continue
		}
		if from := cause(f, x); from != "" {
			faults[from]++
		} else {
			unknown++
		}
	}
	for _, t := range f.Tickets {
		if t.FromTicket != "" && t.Withdrawn.IsZero() {
			faults[t.FromTicket]++ // A correction without a review's finding.
		}
	}
	var first, found, second []row
	for _, t := range f.Tickets {
		if !t.Merged {
			continue
		}
		right := 1.0
		if refused[t.Ticket] || slices.ContainsFunc(t.Attempts, func(a work.AttemptHistory) bool { return a.Refused }) {
			right = 0
		}
		first = append(first, ofTicket(t, right))
		found = append(found, ofTicket(t, float64(faults[t.Ticket])))
		again := 0.0
		// Not the number of attempts: in an earlier build one implementer could have several.
		if slices.ContainsFunc(t.Attempts, func(a work.AttemptHistory) bool { return !a.Taken.IsZero() }) {
			again = 1
		}
		second = append(second, ofTicket(t, again))
	}
	r.values = []value{
		{"merged with the first submission", first, share},
		{"findings that led to a correction, for each merged ticket", found, sumBy(func(rows []row) float64 { return float64(len(rows)) })},
		{"given to a second implementer", second, share},
	}
	if unknown > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("ticket not known: %d findings that led to a correction. No ticket has them, so the second value is too low", unknown))
	}
	if f.whole != nil {
		r.Definition, r.values = "Share of tickets that were merged with their first submission.", r.values[:1]
		r.Missing = []string{"faults found afterwards: those of the tickets merged in the span are not found yet"}
	}
	return r
}

// cause is the ticket that a finding came from, or empty if nobody named it and
// its stage does not have exactly one.
func cause(f facts, x work.FindingHistory) string {
	if x.FromTicket != "" {
		return x.FromTicket
	}
	var only string
	for _, t := range f.Tickets {
		if t.Correction || !t.Withdrawn.IsZero() || !slices.Contains(t.Stages, x.Stage) {
			continue
		}
		if only != "" {
			return ""
		}
		only = t.Ticket
	}
	return only
}
