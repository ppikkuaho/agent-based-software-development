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
	work.ProjectState
	Initial  []InitialRecovery `json:",omitempty"`
	Attempts []Recovery
}

func Inspect(p project.Project) (Inspection, error) {
	inv, err := work.Inspect(p)
	if err != nil {
		return Inspection{}, err
	}
	out := Inspection{ProjectState: inv.ProjectState}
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
		checkout := development.Workspace{Root: r.Worktree, Base: r.Target.Base}
		if r.Head, err = checkout.Pin(); err != nil {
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
