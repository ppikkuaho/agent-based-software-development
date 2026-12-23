package integration

import (
	"time"

	"gui2/internal/work"
)

// Base is main's tip in the private authority checked against local policy.
func (q Queue) Base() (string, error) {
	if err := q.preflight(); err != nil {
		return "", err
	}
	return fetchMain(q.Checkout, q.Authority)
}

// fetchMain pins the authority's tip and makes it available in dir, without
// moving a ref or relying on a shared FETCH_HEAD.
func fetchMain(dir, authority string) (string, error) {
	tip, err := output(authority, "git", "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return "", err
	}
	_, err = output(dir, "git", "fetch", "--no-tags", "--no-write-fetch-head", authority, tip)
	return tip, err
}

// Deliver follows the local train until its terminal record. The shared
// client normally follows via an installed queue-host release; this private
// queue uses its own results file at the client's cadence, without a deadline.
func (q Queue) Deliver(s *work.Store, a work.Attempt) (work.Observation, error) {
	for {
		if err := q.Land(s, a); err != nil {
			return work.Observation{}, err
		}
		l, err := s.Landing(a)
		if err != nil {
			return work.Observation{}, err
		}
		if l.Observation != nil {
			return *l.Observation, nil
		}
		time.Sleep(2 * time.Second) // landing/submit.py:137
	}
}

// Land takes the next step for a submission without waiting: it offers it to
// the queue once, or records what became of it. An error means that this is
// not known. It never offers a submission again.
func (q Queue) Land(s *work.Store, a work.Attempt) error {
	if _, err := q.Enqueue(s, a); err != nil {
		return err
	}
	_, err := q.observe(s, a)
	return err
}
