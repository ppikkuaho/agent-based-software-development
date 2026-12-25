package execution

import (
	"gui2/internal/project"
	"gui2/internal/work"
)

// Inspection is who has what work and where. What was planned, designed and
// reviewed has commands of its own.
type Inspection struct {
	Entry             *work.Entry             `json:",omitempty"`
	AssignmentInForce string                  `json:",omitempty"`
	AssignmentChanges []work.AssignmentChange `json:",omitempty"`
	Paused            bool
	Slots             *int             // how many implementers may work at once, null until it is set
	Initial           []LaunchPresence `json:",omitempty"` // only those at work or uncertain
	Attempts          []AttemptPresence
}

// OwnerLive is an observation, never a lease. Without an owner, a detached
// tool can still be at work.
type LaunchPresence struct {
	work.Launch
	OwnerLive bool
}

type AttemptPresence struct {
	work.Outstanding
	OwnerLive bool
	Worktree  string
}

func Inspect(p project.Project) (Inspection, error) {
	inv, err := work.Inspect(p)
	out := Inspection{Entry: inv.Entry, AssignmentInForce: inv.AssignmentInForce, AssignmentChanges: inv.AssignmentChanges, Paused: inv.Paused, Slots: inv.Slots}
	if err != nil || len(inv.Attempts) == 0 && len(inv.Launches) == 0 {
		return out, err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return out, err
	}
	for _, launch := range inv.Launches {
		l := LaunchPresence{Launch: launch}
		// A later start of the same job has the same lock.
		if l.NotStarted == "" {
			if l.OwnerLive, err = held(initialLock(dir, l.Job)); err != nil {
				return out, err
			}
		}
		if l.OwnerLive || l.Session == nil && l.NotStarted == "" {
			out.Initial = append(out.Initial, l)
		}
	}
	for _, item := range inv.Attempts {
		a := AttemptPresence{Outstanding: item, Worktree: rootOf(dir, item)}
		if a.OwnerLive, err = held(lockPath(dir, a.Worktree)); err != nil {
			return out, err
		}
		out.Attempts = append(out.Attempts, a)
	}
	return out, nil
}
