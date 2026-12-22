package integration

import (
	"time"

	"gui2/internal/work"
)

// Base pins the authority's tip without relying on a shared FETCH_HEAD.
// Fetch only from the same private authority checked against local policy.
func (q Queue) Base() (string, error) {
	if err := q.preflight("HEAD"); err != nil {
		return "", err
	}
	base, err := output(q.Authority, "git", "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return "", err
	}
	_, err = output(q.Checkout, "git", "fetch", "--no-tags", "--no-write-fetch-head", q.Authority, base)
	return base, err
}

// Deliver follows the local train until its terminal record. The shared
// client normally follows via an installed queue-host release; this private
// queue uses its own results file at the client's cadence, without a deadline.
func (q Queue) Deliver(s *work.Store, a work.Attempt) (work.Observation, error) {
	if _, err := q.Enqueue(s, a); err != nil {
		return work.Observation{}, err
	}
	for {
		o, err := q.observe(s, a)
		if err != nil {
			return work.Observation{}, err
		}
		if o != nil {
			return *o, nil
		}
		time.Sleep(2 * time.Second) // landing/submit.py:137
	}
}

// Pickup performs one pass, never waiting on a train or resubmitting an
// uncertain push. It is also safe to race the original delivery observer.
type Pickup struct {
	work.Attempt
	QueueID  string            `json:",omitempty"`
	Observed *work.Observation `json:",omitempty"`
	Problem  string            `json:",omitempty"`
}

func (q Queue) Pickup(s *work.Store, attempts []work.Attempt) []Pickup {
	var results []Pickup
	for _, a := range attempts {
		item := Pickup{Attempt: a}
		id, err := q.Enqueue(s, a)
		item.QueueID = id
		if err == nil {
			item.Observed, err = q.observe(s, a)
		}
		if err != nil {
			item.Problem = err.Error()
		}
		results = append(results, item)
	}
	return results
}
