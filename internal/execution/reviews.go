package execution

import (
	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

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

// RecheckInput gives the original reviewer the fix in a checkout of its own,
// next to the version it reviewed.
func (r Runner) RecheckInput(s *work.Store, reviewer project.Session, decision string, published func(string) ([]string, error)) (RecheckInput, error) {
	order, version, err := s.ReviewFix(reviewer, decision)
	if err != nil {
		return RecheckInput{}, err
	}
	if _, err = published(version); err != nil {
		return RecheckInput{}, err
	}
	checkout, err := development.RecheckCheckout(r.Project, decision, version)
	if err != nil {
		return RecheckInput{}, err
	}
	return RecheckInput{decision, version, checkout.Root, order}, nil
}
