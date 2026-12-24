package figures

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gui2/internal/work"
)

const falseAlarms = ", false alarms among its "

func init() { add(5, safeguards) }

func safeguards(f facts) Figure {
	r := Figure{Name: "Tests and reviews",
		Definition: "For each check, long test and kind of review: how often, how long, cost, how many failed or found something. " +
			"False alarm of a check: it refused a commit that later passed unchanged. False alarm of a review: a finding that was dismissed."}
	alarms := "false alarms of long tests, as a pass after a failure can also be a repair"
	r.values = slices.Concat(f.checks(), f.longTests(), f.reviews())
	if f.whole != nil {
		r.values = slices.DeleteFunc(r.values, func(v value) bool { return strings.Contains(v.name, falseAlarms) })
		r.Definition, _, _ = strings.Cut(r.Definition, " False alarm")
		alarms = "false alarms, because the later pass or decision can lie after the end of the span"
	}
	reviews := f
	reviews.calls = slices.DeleteFunc(slices.Clone(f.calls), func(c call) bool { return !isReview(c.role) })
	r.Missing = append(reviews.notInCosts(),
		"what a check or a long test costs in money: only its time is known",
		alarms,
		"the checks of a try that broke off, or that waited and was made again, those of several changes together that did not pass, and those of main alone after a failure")
	earlier, merges := 0, f.all().Merges
	for _, t := range f.all().Tickets {
		for _, a := range t.Attempts {
			if !a.Submitted.IsZero() && f.in(a.Submitted) && !slices.ContainsFunc(merges, func(m work.MergeHistory) bool { return m.Ticket == t.Ticket && m.Attempt == a.Number }) {
				earlier++
			}
		}
	}
	if earlier > 0 {
		until := ""
		if len(merges) > 0 {
			until = " before " + merges[0].Submitted.Local().Format("2006-01-02 15:04")
		}
		r.Missing = append(r.Missing, fmt.Sprintf("the checks of the way to main%s, which an earlier build made for %d submissions", until, earlier))
	}
	return r
}

// checks counts only what ran: Seconds has no check whose files had passed.
func (f facts) checks() (values []value) {
	type runs struct{ took, failed, refused []row }
	of := map[string]*runs{}
	for i, m := range f.Merges {
		for name, seconds := range m.Seconds {
			c := of[name]
			if c == nil {
				c = &runs{}
				of[name] = c
			}
			c.took = append(c.took, row{value: seconds})
			c.failed = append(c.failed, yes(fails(m, name)))
			if m.Outcome == work.NotMerged && fails(m, name) {
				c.refused = append(c.refused, yes(slices.ContainsFunc(f.Merges[i+1:], func(later work.MergeHistory) bool {
					_, ran := later.Seconds[name]
					return later.Commit == m.Commit && (later.Outcome == work.Merged || ran && !fails(later, name))
				})))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(of)) {
		c := of[name]
		values = append(values,
			value{"check " + name, c.took, inAll("s", time.Second)},
			value{"check " + name + ", failed", c.failed, many},
			value{"check " + name + falseAlarms + "refusals", c.refused, many})
	}
	return values
}

func fails(m work.MergeHistory, check string) bool {
	return slices.ContainsFunc(m.Failed, func(c work.FailedCheck) bool { return c.Check == check })
}

type trial struct {
	test, outcome string
	took          time.Duration
	ended         time.Time
}

func readTrials(s *work.Store) (trials []trial, err error) {
	all, err := s.Trials()
	if err != nil {
		return nil, err
	}
	for _, t := range all {
		began, err := time.Parse(time.RFC3339Nano, t.Began)
		if err != nil {
			return nil, err
		}
		ended, err := time.Parse(time.RFC3339Nano, t.Ended)
		if err != nil {
			return nil, err
		}
		trials = append(trials, trial{t.Test, t.Outcome, ended.Sub(began), ended})
	}
	return trials, nil
}

func (f facts) longTests() (values []value) {
	took, outcomes := map[string][]row{}, map[string]map[string]int{}
	for _, t := range f.trials {
		if outcomes[t.test] == nil {
			outcomes[t.test] = map[string]int{}
		}
		took[t.test] = append(took[t.test], row{value: t.took.Minutes()})
		outcomes[t.test][t.outcome]++
	}
	for _, name := range slices.Sorted(maps.Keys(took)) {
		n := outcomes[name]
		values = append(values, value{"long test " + name, took[name], func(rows []row, few bool) string {
			text := fmt.Sprintf("%s, %d passed, %d failed", inAll("min", time.Minute)(rows, few), n[work.Pass], n[work.Fail])
			if u := n[work.Unknown]; u > 0 {
				text += fmt.Sprintf(", %d could not judge", u)
			}
			return text
		}})
	}
	return values
}

func isReview(role string) bool { return role == work.FunctionalQA || role == work.CodeReview }

func (f facts) reviews() (values []value) {
	for _, kind := range []string{work.FunctionalQA, work.CodeReview} {
		var took, cost, found, dismissed []row
		for _, v := range f.Reviews {
			if v.Kind == kind && v.Findings != nil {
				took = append(took, row{value: v.Reported.Sub(v.Started).Minutes()})
				found = append(found, yes(*v.Findings > 0))
			}
		}
		for _, x := range f.Findings {
			if x.Review == kind {
				dismissed = append(dismissed, yes(x.Disposition == "dismiss"))
			}
		}
		// A review is a conversation, which also has its rechecks.
		for _, c := range f.Conversations {
			if c.Role == kind {
				cost = append(cost, row{})
			}
		}
		if len(cost)+len(took) == 0 {
			continue
		}
		spent, priced := 0.0, false
		for _, c := range f.calls {
			if c.role == kind && c.price != nil {
				spent, priced = spent+*c.price, true
			}
		}
		values = append(values,
			value{kind + ", from its start to its report", took, inAll("min", time.Minute)},
			value{kind + ", cost with its rechecks", cost, func(rows []row, _ bool) string {
				if !priced {
					return notKnown
				}
				if f.whole != nil { // The rest of a review can lie outside.
					return fmt.Sprintf("$%.2f", spent)
				}
				return fmt.Sprintf("$%.2f, for each review $%.2f", spent, spent/float64(len(rows)))
			}},
			value{kind + ", found something", found, many},
			value{kind + falseAlarms + "findings", dismissed, many})
	}
	return values
}

func yes(is bool) row {
	if is {
		return row{value: 1}
	}
	return row{}
}

// many is how many rows have a value other than 0, and their share.
func many(rows []row, few bool) string {
	n := 0
	for _, r := range rows {
		if r.value != 0 {
			n++
		}
	}
	return strings.TrimSuffix(fmt.Sprintf("%d, %s", n, share(rows, few)), ", ")
}

// inAll adds the sum to the middle. The values are times in that unit.
func inAll(name string, unit time.Duration) together {
	return func(rows []row, few bool) string {
		hours := sumBy(func([]row) float64 { return float64(time.Hour) / float64(unit) })
		return middle(name)(rows, few) + ", " + hours(rows, few) + " hours in all"
	}
}
