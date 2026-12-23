// Package integration fixes the checked submission and reconciles its landing.
package integration

import (
	"errors"
	"strings"

	"gui2/internal/development"
	"gui2/internal/work"
)

// Submit resolves the attempt before touching Git or external evidence. The
// target has been matched to the actual session by Work. Only Work changes
// capacity, as a consequence of recording this submission.
func Submit(store *work.Store, target work.Target, checks development.GoCheck, sub work.Submission) (*work.Receipt, error) {
	actual, err := store.Target(sub.Attempt, target.Session)
	if err != nil {
		return nil, err
	}
	if actual != target {
		return nil, work.ErrAttempt
	}
	prior, err := store.Receipt(sub.Attempt)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		if prior.Submission != sub {
			return nil, work.ErrChanged
		}
		return prior, nil
	}
	r := sub.Report
	if strings.TrimSpace(r.Changes+r.Verification+r.Tests+r.Refactoring+r.Limits+r.OpenIssues) == "" {
		return nil, errors.New("submission report required")
	}
	if err = checks.Passing(target.Root, sub.Run, sub.Revision); err != nil {
		return nil, err
	}
	w := development.Workspace{Root: target.Root, Base: target.Base}
	files, err := w.Changes(sub.Revision)
	if err != nil {
		return nil, err
	}
	// The queue would never be offered such a commit. Refuse it while its
	// implementer can still correct it, not after it counts as submitted.
	authority, err := output(target.Root, "git", "remote", "get-url", "origin")
	if err != nil {
		return nil, err
	}
	if err = keepsPolicy(target.Root, authority, sub.Revision); err != nil {
		return nil, err
	}
	return store.Record(sub, files)
}
