package execution

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Recovery is an observation, never a lease. An absent process or a quiet
// journal cannot prove that a detached tool has no outstanding effects.
type Recovery struct {
	work.Outstanding
	OwnerLive   bool
	Activity    sessions.Activity
	Worktree    string
	Head        string
	WorkingPIDs []int
	Problems    []string `json:",omitempty"`
}

type Inspection struct {
	Reviews            []work.ReviewStatus      `json:",omitempty"`
	ProductionSlots    *int                     `json:",omitempty"`
	Details            []work.DetailReceipt     `json:",omitempty"`
	PlannerAssignments []work.PlannerAssignment `json:",omitempty"`
	DesignRevisions    []work.DesignRevision    `json:",omitempty"`
	ReleasedPlanning   []work.PlanningHandoff   `json:",omitempty"`
	HeldPlanning       []work.PlanningHandoff   `json:",omitempty"`
	Proposals          []work.ProposalPair      `json:",omitempty"`
	Architecture       *work.ArchitectureView   `json:",omitempty"`
	Initial            []InitialRecovery        `json:",omitempty"`
	Entry              *work.Entry              `json:",omitempty"`
	Authorized, Paused bool
	Slots              *int
	Attempts           []Recovery
}

func Inspect(p project.Project) (Inspection, error) {
	inv, err := work.Inspect(p)
	if err != nil {
		return Inspection{}, err
	}
	out := Inspection{Reviews: inv.Reviews, ProductionSlots: inv.ProductionSlots, Details: inv.Details, PlannerAssignments: inv.PlannerAssignments, DesignRevisions: inv.DesignRevisions, ReleasedPlanning: inv.ReleasedPlanning, HeldPlanning: inv.HeldPlanning, Proposals: inv.Proposals, Architecture: inv.Architecture, Entry: inv.Entry, Authorized: inv.Authorized, Paused: inv.Paused, Slots: inv.Slots}
	if len(inv.Attempts) == 0 && len(inv.Launches) == 0 {
		return out, nil
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return out, err
	}
	reviews := map[string]bool{}
	for _, review := range inv.Reviews {
		reviews[review.Job] = true
	}
	for _, launch := range inv.Launches {
		root := p.Workspace
		if reviews[launch.Job] {
			root = development.ReviewRoot(launch.Evidence)
		}
		out.Initial = append(out.Initial, inspectInitial(dir, root, launch))
	}
	for _, item := range inv.Attempts {
		r := Recovery{Outstanding: item, Worktree: development.TicketRoot(dir, item.Ticket)}
		live, e := ownerLive(lockPath(dir, item.Ticket))
		r.OwnerLive = live
		if e != nil {
			r.Problems = append(r.Problems, e.Error())
		}
		if !live {
			r.inspect()
		}
		out.Attempts = append(out.Attempts, r)
	}
	return out, nil
}

// Startup checks durable assignments before a fresh start. An absent
// owner does not authorize another worker. Pass only quiet, already submitted
// attempts to Integration. A concurrent observer still needs Work's single
// landing reservation; this snapshot cannot grant one.
type Restart struct {
	Submissions []work.Attempt
	Investigate []work.Attempt
}

func (r Runner) Startup() (Restart, error) {
	var plan Restart
	state, err := Inspect(r.Project)
	if err != nil {
		return plan, err
	}
	if !state.Authorized && state.ProductionSlots == nil {
		return plan, work.ErrAuthority
	}
	if state.Paused {
		return plan, work.ErrPaused
	}
	for _, item := range state.Attempts {
		if item.OwnerLive || item.Observation != nil {
			continue
		}
		if item.Receipt == nil || len(item.Unconfirmed) != 0 || item.quietAt(item.Receipt.Revision) != nil {
			plan.Investigate = append(plan.Investigate, item.Attempt)
			continue
		}
		plan.Submissions = append(plan.Submissions, item.Attempt)
	}
	return plan, nil
}

func ownerLive(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

func (r *Recovery) inspect() {
	var err error
	if r.Target == nil {
		r.Problems = append(r.Problems, "no confirmed session attachment; investigate original start")
	} else if r.Target.Root != r.Worktree {
		r.Problems = append(r.Problems, "unexpected ticket worktree")
	} else {
		r.Activity, err = sessions.Inspect(r.Target.Session, r.Worktree)
		if err != nil {
			r.Problems = append(r.Problems, err.Error())
		}
		if r.Activity.Busy {
			return
		}
		r.Head, err = (development.Workspace{Root: r.Worktree, Base: r.Target.Base}).Pin()
		if err != nil {
			r.Problems = append(r.Problems, err.Error())
		}
	}
	r.WorkingPIDs, err = workingPIDs(r.Worktree)
	if err != nil {
		r.Problems = append(r.Problems, err.Error())
	}
}

// Only ask for process IDs with a cwd in this ticket. Do not copy command
// lines or environments. lsof returns 1 for an empty selection on macOS.
func workingPIDs(root string) ([]int, error) {
	if _, err := os.Stat(root); err != nil {
		return nil, err
	}
	cmd := exec.Command("lsof", "-nP", "-a", "-d", "cwd", "-Fp", "+D", root)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || stderr.Len() != 0) {
		return nil, fmt.Errorf("check remaining processes: %w: %s", err, stderr.String())
	}
	var ids []int
	for _, line := range strings.Fields(string(data)) {
		if strings.HasPrefix(line, "p") {
			id, err := strconv.Atoi(line[1:])
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// The runner already holds the ticket lock here. Do not consume a correction
// or presume a lost owner has stopped just because the lock was free.
func canRecall(dir string, t work.Target, revision string) error {
	r := Recovery{Outstanding: work.Outstanding{Attempt: t.Attempt, Target: &t}, Worktree: development.TicketRoot(dir, t.Ticket)}
	r.inspect()
	return r.quietAt(revision)
}

func (r Recovery) quietAt(revision string) error {
	if len(r.Problems) > 0 {
		return fmt.Errorf("investigate original assignment: %s", strings.Join(r.Problems, "; "))
	}
	if r.Activity.Busy || r.Activity.UnfinishedTools != 0 || len(r.WorkingPIDs) > 0 || (r.Activity.Status != "done" && r.Activity.Status != "idle") {
		return fmt.Errorf("investigate original session %s before recall: %+v, ticket processes %v", r.Target.Session.ID, r.Activity, r.WorkingPIDs)
	}
	if revision != "" && r.Head != revision {
		return errors.New("retained checkout differs from submission; investigate before continuing")
	}
	return nil
}
