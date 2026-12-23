package execution

import (
	"encoding/json"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func (r Runner) Review(job string, fetchPublished func(string, string) error) (sessions.Outcome, error) {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return sessions.Outcome{}, err
	}
	for _, due := range inv.Reviews {
		if due.Job == job {
			if due.Reserved != "" {
				return sessions.Outcome{}, work.ErrReserved
			}
			return r.startReview(due.ReviewJob, reviewRole(due.Kind), fetchPublished)
		}
	}
	return sessions.Outcome{}, work.ErrStale
}

func reviewRole(kind string) sessions.Role {
	if kind == work.CodeReview {
		return codeRole()
	}
	return qaRole()
}

type RecheckInput struct {
	Decision, IntegratedVersion, Checkout string
	Order                                 work.Order
}

// Both a still-active reviewer and a later turn see the same separate checkout.
func (r Runner) RecheckInput(s *work.Store, reviewer project.Session, decision string, fetchPublished func(string, string) error) (RecheckInput, error) {
	order, version, err := s.ReviewFix(reviewer, decision)
	if err != nil {
		return RecheckInput{}, err
	}
	if err = fetchPublished(r.Project.Workspace, version); err != nil {
		return RecheckInput{}, err
	}
	checkout, err := development.RecheckCheckout(r.Project, decision, version)
	if err != nil {
		return RecheckInput{}, err
	}
	return RecheckInput{decision, version, checkout.Root, order}, nil
}

// Resume in the original accepted checkout. The linked fix is an additional
// assignment, not a replacement of the reviewer's initial working directory.
func (r Runner) Recheck(s *work.Store, decision string, fetchPublished func(string, string) error) (sessions.Outcome, error) {
	target, err := s.RecheckTarget(decision)
	if err != nil {
		return sessions.Outcome{}, err
	}
	root := development.ReviewRoot(target.Launch)
	return r.runRole(target.Job, reviewRole(target.ReviewKind()), &target.Session, func(s *work.Store, _ string) (roleInput, error) {
		if err := quietRole(target.Session, target.Previous, root); err != nil {
			return roleInput{}, err
		}
		input, err := r.RecheckInput(s, target.Session, decision, fetchPublished)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(input)
		return roleInput{text: string(data), directory: root}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) { return s.TakeRecheck(target, evidence) })
}
