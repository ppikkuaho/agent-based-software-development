package integration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/work"
)

// Reconcile only observes the existing operation. Refuse to infer success
// from a pushed ref, a check of the ticket, or a successful process exit.
func (q Queue) Reconcile(s *work.Store, a work.Attempt) (work.Observation, error) {
	if s.Workspace() != q.Checkout {
		return work.Observation{}, work.ErrAuthority
	}
	l, err := s.Landing(a)
	if err != nil {
		return work.Observation{}, err
	}
	if l.Observation != nil {
		return *l.Observation, nil
	}
	row, err := q.result(l)
	if err != nil {
		return work.Observation{}, err
	}
	o, err := q.verify(row)
	if err != nil {
		return work.Observation{}, err
	}
	if err = s.Observe(a, o); err != nil {
		return work.Observation{}, err
	}
	return o, nil
}

func (q Queue) verify(row queueResult) (work.Observation, error) {
	var blank work.Observation
	if row.Kind != "code" || row.Tested == "" || !strings.HasPrefix(row.Item, "item-") || row.Item != filepath.Base(row.Item) {
		return blank, ErrPending
	}
	parents, err := output(q.Authority, "git", "show", "-s", "--format=%H %P", row.Tested, "--")
	if err != nil {
		return blank, err
	}
	ids := strings.Fields(parents)
	if len(ids) != 3 || ids[0] != row.Tested || ids[2] != row.Candidate {
		return blank, errors.New("queue merge does not match submission")
	}
	data, err := os.ReadFile(filepath.Join(q.State, "jobs", row.Item, "gui2-go", "gui2.run"))
	if err != nil {
		return blank, err
	}
	run := string(data)
	check, err := q.Checks.Result(run)
	if err != nil {
		return blank, err
	}
	if check.Revision != row.Tested {
		return blank, errors.New("gate checked a different candidate")
	}
	o := work.Observation{Base: ids[1], Combined: row.Tested, QueueID: row.ID, Evidence: run}
	switch row.Outcome {
	case "landed":
		if row.Merge != row.Tested || len(row.Failures) != 0 {
			return blank, errors.New("published tip differs from checked merge")
		}
		if err = q.Checks.Passing(run, row.Tested); err != nil {
			return blank, err
		}
		if _, err = output(q.Authority, "git", "merge-base", "--is-ancestor", row.Merge, "refs/heads/main"); err != nil {
			return blank, err
		}
	case "refused":
		if row.Merge != "" || check.Outcome != "fail" || len(row.Failures) != 1 || row.Failures[0] != "gui2-go" {
			return blank, ErrPending
		}
		o.Failure = "combined-check"
	default:
		return blank, ErrPending
	}
	return o, nil
}
