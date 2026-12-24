package execution

import (
	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

// Mainline answers for a version on main. Merging does.
type Mainline interface {
	// Published refuses a version that is not on main. It returns the history
	// up to it.
	Published(version string) ([]string, error)
	// MergeCheck is a fact for the reviewer. It never holds up a review.
	MergeCheck(s *work.Store, version string) merging.MergeCheck
}

type RecheckInput struct {
	Decision, IntegratedVersion, Checkout string
	Order                                 work.Order
	MergeCheck                            merging.MergeCheck
}

// RecheckInput gives the original reviewer the fix in a checkout of its own,
// next to the version it reviewed.
func (r Runner) RecheckInput(s *work.Store, reviewer project.Session, decision string, main Mainline) (RecheckInput, error) {
	order, version, err := s.ReviewFix(reviewer, decision)
	if err != nil {
		return RecheckInput{}, err
	}
	if _, err = main.Published(version); err != nil {
		return RecheckInput{}, err
	}
	checkout, err := development.RecheckCheckout(r.Project, decision, version)
	if err != nil {
		return RecheckInput{}, err
	}
	return RecheckInput{decision, version, checkout.Root, order, main.MergeCheck(s, version)}, nil
}
