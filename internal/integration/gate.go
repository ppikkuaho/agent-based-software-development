package integration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/development"
)

// The train names the job directory jobs/<item>/gui2-go. Its contents can
// expire before the submitting process returns. Keep the small join key with
// the project checks, not just in the train's temporary output directory.
func RecordGate(runs, junit, run string) error {
	suite := filepath.Dir(junit)
	item := filepath.Base(filepath.Dir(suite))
	if !filepath.IsAbs(runs) || !filepath.IsAbs(junit) || filepath.Base(suite) != "gui2-go" || !strings.HasPrefix(item, "item-") || !strings.HasPrefix(run, "run-") || filepath.Base(run) != run {
		return errors.New("unexpected landing gate identity")
	}
	dir := filepath.Join(runs, "gates")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Never replace evidence for a different invocation. An incomplete write
	// cannot produce a verdict: the train retries infrastructure errors under
	// a different item ID. Keep the local copy for the train and old clients.
	if err := saveRunID(filepath.Join(dir, item), run); err != nil {
		return err
	}
	return saveRunID(filepath.Join(suite, "gui2.run"), run)
}

func saveRunID(path, run string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(run)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// A surviving job receipt must agree with the retained record. Older jobs
// have only the transient key; neither key is proof of a pass by itself.
func (q Queue) gateRun(item string) (string, error) {
	kept, err := os.ReadFile(filepath.Join(q.Checks.Runs, "gates", item))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	job, jobErr := os.ReadFile(filepath.Join(q.State, "jobs", item, "gui2-go", "gui2.run"))
	if err != nil {
		return string(job), jobErr
	}
	if jobErr != nil && !errors.Is(jobErr, os.ErrNotExist) {
		return "", jobErr
	}
	if jobErr == nil && string(job) != string(kept) {
		return "", errors.New("conflicting landing check references")
	}
	return string(kept), nil
}

// MergeCheck is how the queue checked exactly this version of main, as it was
// recorded. It asks no pool and judges nothing. Most versions of older projects
// never went through the queue, so a missing check is no error. No other
// version's check stands in for it.
func (q Queue) MergeCheck(version string) development.MergeCheck {
	check, err := q.mergeCheck(version)
	if err != nil {
		check.Reason = err.Error()
	}
	if check.Outcome == "" {
		check.Outcome = "missing"
	}
	return check
}

func (q Queue) mergeCheck(version string) (check development.MergeCheck, err error) {
	rows, err := q.results()
	if err != nil {
		return check, err
	}
	// Not by the stream: all that comes from outside shares one.
	var item string
	for _, row := range rows {
		if row.Outcome == "landed" && row.Merge == version {
			item = row.Item
		}
	}
	if item == "" {
		return check, nil
	}
	if !strings.HasPrefix(item, "item-") || filepath.Base(item) != item {
		return check, errors.New("unexpected landing gate identity")
	}
	run, err := q.gateRun(item)
	if err != nil {
		return check, err
	}
	ran, err := q.Checks.Recorded(run)
	if err != nil {
		return check, err
	}
	// Without a result, what was asked can still tell the commit, or nothing can.
	if ran.Revision != version && (ran.Revision != "" || ran.Missing == "") {
		return check, errOtherCandidate
	}
	check.Run = filepath.Join(q.Checks.Runs, run)
	if ran.Missing != "" {
		return check, errors.New(ran.Missing)
	}
	check.Outcome = ran.Outcome
	if len(ran.Checks) > 1 {
		for _, c := range ran.Checks {
			check.Checks = append(check.Checks, development.NamedOutcome{Name: c.Name, Outcome: c.Outcome})
		}
	}
	return check, nil
}
