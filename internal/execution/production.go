package execution

import (
	"errors"
	"fmt"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

type InitialEffort struct{ ArchitectEffort, CoordinatorEffort string }
type InitialJobs struct {
	work.Entry
	InitialEffort
}

func architectRole() sessions.Role   { return sessions.Role{Model: "gpt-6.3-astra"} }
func coordinatorRole() sessions.Role { return sessions.Role{Model: "gpt-6.3-astra"} }

// Each responsibility survives independently. The launch reservation, not
// this snapshot or a previous process exit, decides competing starts.
func (r Runner) StartInitialJobs(j InitialJobs) error {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return err
	}
	if inv.Entry == nil || *inv.Entry != j.Entry {
		return work.ErrAuthority
	}
	start := func(job string, role sessions.Role, effort string) error {
		for _, l := range inv.Launches {
			if l.Job == job && l.NotStarted == "" {
				return nil
			}
		}
		_, err := r.startInitial(j.Entry, job, role, effort)
		if err != nil {
			return fmt.Errorf("%s: %w", job, err)
		}
		return nil
	}
	coord := make(chan error, 1)
	go func() { coord <- start(j.CoordinatorJob, coordinatorRole(), j.CoordinatorEffort) }()
	arch := start(j.ArchitectureJob, architectRole(), j.ArchitectEffort)
	return errors.Join(arch, <-coord)
}
