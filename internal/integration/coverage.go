package integration

import (
	"errors"
	"fmt"

	"gui2/internal/work"
)

// Coverage checks publication and ancestry, never whether a capability is
// satisfactory. A later main tip does not change the version assessed.
func (q Queue) Coverage(view work.StageEvidence, version string) (work.Coverage, error) {
	if err := q.preflight("HEAD"); err != nil {
		return work.Coverage{}, err
	}
	actual, err := output(q.Authority, "git", "rev-parse", "--verify", "--end-of-options", version+"^{commit}")
	if err != nil {
		return work.Coverage{}, err
	}
	if actual != version {
		return work.Coverage{}, errors.New("assessment must name a full integrated commit")
	}
	if _, err = output(q.Authority, "git", "merge-base", "--is-ancestor", version, "refs/heads/main"); err != nil {
		return work.Coverage{}, fmt.Errorf("assessment version not published: %w", err)
	}
	covered := make(map[string]string)
	for _, ticket := range view.Tickets {
		if ticket.CompletionEvidence == "" || len(ticket.Attempts) == 0 {
			continue
		}
		last := ticket.Attempts[len(ticket.Attempts)-1].Observation
		if last == nil || last.Failure != "" {
			continue
		}
		if _, err = output(q.Authority, "git", "merge-base", "--is-ancestor", last.Combined, version); err != nil {
			return work.Coverage{}, fmt.Errorf("assessed version does not contain ticket %s: %w", ticket.Order.Ticket, err)
		}
		covered[ticket.Order.Ticket] = last.Combined
	}
	return work.Coverage{Version: version, Publications: covered}, nil
}
