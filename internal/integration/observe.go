package integration

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"

	"gui2/internal/work"
)

var errOtherCandidate = errors.New("gate checked a different candidate")

// Refuse to infer success from a pushed ref, a check of the ticket, or a
// successful process exit.
// A nil observation with no error means the train has not reported yet.
// A terminal row whose evidence cannot be verified must not be polled away.
func (q Queue) observe(s *work.Store, a work.Attempt) (*work.Observation, error) {
	if s.Workspace() != q.Checkout {
		return nil, work.ErrAuthority
	}
	l, err := s.Landing(a)
	if err != nil {
		return nil, err
	}
	if l.Observation != nil {
		return l.Observation, nil
	}
	row, err := q.result(l)
	if errors.Is(err, ErrPending) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o, err := q.verify(row)
	if err != nil {
		return nil, err
	}
	if err = s.Observe(a, o); err != nil {
		return nil, err
	}
	return &o, nil
}

func (q Queue) verify(row queueResult) (work.Observation, error) {
	var blank work.Observation
	if row.Outcome == "refused" && row.Tested == "" && row.Item == "" && row.Merge == "" && strings.HasPrefix(row.Reason, "merge conflict:") {
		return q.conflict(row.Candidate, row.ID, row.Reason), nil
	}
	// The check could not run, after the train's own second try. That is a
	// certain end without a verdict, for the coordinator to act on. It is not
	// repeated here: each try leaves its input on the pool's server.
	if row.Outcome == "refused" && row.Merge == "" && strings.HasPrefix(row.Reason, "infrastructure:") {
		base, err := output(q.Authority, "git", "rev-parse", "--verify", "refs/heads/main")
		return work.Observation{Base: base, QueueID: row.ID, Failure: "refused", Evidence: row.Reason}, err
	}
	if row.Kind != "code" || row.Tested == "" || !strings.HasPrefix(row.Item, "item-") || row.Item != filepath.Base(row.Item) {
		return blank, ErrPending
	}
	parents, err := output(q.Authority, "git", "show", "-s", "--format=%H %P %T", row.Tested, "--")
	if err != nil {
		return blank, err
	}
	ids := strings.Fields(parents)
	if len(ids) != 4 || ids[0] != row.Tested || ids[2] != row.Candidate {
		return blank, errors.New("queue merge does not match submission")
	}
	run, err := q.gateRun(row.Item)
	if err != nil {
		return blank, err
	}
	check, err := q.Checks.Result(run)
	if err != nil {
		return blank, err
	}
	if check.Revision != row.Tested {
		return blank, errOtherCandidate
	}
	o := work.Observation{Base: ids[1], Combined: row.Tested, QueueID: row.ID, Evidence: run}
	switch row.Outcome {
	case "landed":
		if row.Merge != row.Tested || len(row.Failures) != 0 {
			return blank, errors.New("published tip differs from checked merge")
		}
		if err = q.Checks.Published(q.Authority, check); err != nil {
			return blank, err
		}
		if _, err = output(q.Authority, "git", "merge-base", "--is-ancestor", row.Merge, "refs/heads/main"); err != nil {
			return blank, err
		}
	case "refused":
		if row.Merge != "" || check.Outcome != "fail" || len(row.Failures) != 1 || row.Failures[0] != "gui2-go" {
			return blank, ErrPending
		}
		o.Failure, o.Evidence = "combined-check", check.FailedRun()
	default:
		return blank, ErrPending
	}
	return o, nil
}

// Neither the presubmit refusal nor the later train refusal records the
// original main tip. Never guess from a shared FETCH_HEAD. Record only a
// conflict we can reproduce on an identified current main; preserve the
// refusal itself even if main has since advanced past the problem.
func (q Queue) conflict(revision, id, reason string) work.Observation {
	o := work.Observation{QueueID: id, Failure: "merge-conflict", Evidence: reason}
	base, err := output(q.Authority, "git", "rev-parse", "--verify", "refs/heads/main")
	if err == nil {
		cmd := exec.Command("git", "--attr-source="+base, "merge-tree", "--write-tree", "--name-only", base, revision)
		cmd.Dir = q.Checkout
		if id != "" {
			cmd.Dir = q.Authority
		}
		if err = cmd.Run(); err != nil && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			o.Base = base
			o.Evidence += "\nConflict reproduced on this base; the queue did not record its original base."
			return o
		}
	}
	o.Evidence += "\nOriginal base unavailable; could not reproduce at observation. Investigate before correction."
	return o
}
