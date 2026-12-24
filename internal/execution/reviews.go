package execution

import (
	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

type RecheckInput struct {
	Decision, IntegratedVersion, Checkout string
	Order                                 work.Order
	MergeCheck                            merging.MergeCheck
}

// RecheckInput gives the original reviewer the fix in a checkout of its own,
// next to the version it reviewed.
func (r Runner) RecheckInput(s *work.Store, reviewer project.Session, decision string) (RecheckInput, error) {
	order, version, err := s.ReviewFix(reviewer, decision)
	if err != nil {
		return RecheckInput{}, err
	}
	if _, err = r.Main.Published(version); err != nil {
		return RecheckInput{}, err
	}
	checkout, err := development.RecheckCheckout(r.Project, decision, version)
	if err != nil {
		return RecheckInput{}, err
	}
	return RecheckInput{decision, version, checkout.Root, order, r.Main.MergeCheck(s, version)}, nil
}
