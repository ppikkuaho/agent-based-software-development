package integration

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gui2/internal/work"
)

// Coverage checks publication and ancestry, never whether a capability is
// satisfactory. A later main tip does not change the version assessed.
func (q Queue) Coverage(view work.StageEvidence, version string) (work.Coverage, error) {
	history, err := q.historyAt(version)
	if err != nil {
		return work.Coverage{}, err
	}
	for _, dep := range view.Prerequisites {
		if !slices.Contains(history, dep.IntegratedVersion) {
			return work.Coverage{}, fmt.Errorf("assessed version does not contain accepted stage %s at %s", dep.Stage, dep.IntegratedVersion)
		}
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
		if !slices.Contains(history, last.Combined) {
			return work.Coverage{}, fmt.Errorf("assessed version does not contain ticket %s", ticket.Order.Ticket)
		}
		covered[ticket.Order.Ticket] = last.Combined
	}
	return work.Coverage{Version: version, Publications: covered, Prerequisites: slices.Clone(view.Prerequisites)}, nil
}

func (q Queue) historyAt(version string) ([]string, error) {
	if err := q.preflight("HEAD"); err != nil {
		return nil, err
	}
	// A side-branch commit can be an ancestor even if no user ever got
	// that version. Only a mainline tip can be the assessed integration.
	history, err := output(q.Authority, "git", "rev-list", "--first-parent", "refs/heads/main")
	if err != nil {
		return nil, err
	}
	mainline := strings.Fields(history)
	at := slices.Index(mainline, version)
	if at < 0 {
		return nil, errors.New("assessment must name a published mainline commit")
	}
	return mainline[at:], nil
}

// CheckPublished validates the requested review object without fetching it.
// The runner fetches the exact commit when the job is picked up.
func (q Queue) CheckPublished(version string) error {
	_, err := q.historyAt(version)
	return err
}

// FetchPublished makes the actual assessed object available without
// advancing the project's checkout or substituting a later main tip.
func (q Queue) FetchPublished(checkout, version string) error {
	if checkout != q.Checkout {
		return work.ErrAuthority
	}
	if err := q.CheckPublished(version); err != nil {
		return err
	}
	_, err := output(q.Checkout, "git", "fetch", "--no-tags", "--no-write-fetch-head", q.Authority, version)
	return err
}
