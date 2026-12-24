package development

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gui2/internal/project"
)

// Where a check is that a process follows at this moment.
const (
	Sending   = "being sent"
	Waiting   = "waiting for a machine"
	Starting  = "starting on a machine"
	Running   = "running"
	Finishing = "its result is being collected"
	Unknown   = "unknown" // Why says what the pool answered
)

// Open is a check under way.
type Open struct {
	Check string // the project's name for it, if it has several; empty for a typed command
	Typed bool
	On    string // "mac", or empty for any Linux machine
	State string
	Since time.Time // since it runs, or else since it was asked for
	Why   string    // why it waits, if that is known
}

// Worktree lists the checks under way that were asked for in a worktree.
func (c GoCheck) Worktree(root string) ([]Open, error) {
	return c.open(func(r *request, key string) (bool, error) {
		if key == "gate" || key == "check-part" {
			return false, nil
		}
		if r.Command != nil && r.Check == "" {
			own, err := requestKey(root, r.Revision, []named{{Command: r.Command}})
			return own == key, err
		}
		checks, err := checksAt(root, r.Revision)
		if err != nil {
			return false, nil // not a commit of this project any more
		}
		requests := [][]named{checks}
		for _, n := range checks {
			requests = append(requests, []named{n})
		}
		return slices.ContainsFunc(requests, func(asked []named) bool {
			own, err := requestKey(root, r.Revision, asked)
			return err == nil && own == key
		}), nil
	})
}

// Merged lists the checks under way that the merge queue asked for at a commit.
func (c GoCheck) Merged(revision string) ([]Open, error) {
	return c.open(func(r *request, key string) (bool, error) { return key == "gate" && r.Revision == revision, nil })
}

// open goes over the runs without a result. One that was cut off stays without
// one for ever, so a run counts only while a process holds its lock: the one
// that asked, or the pool's client, which can outlive it.
func (c GoCheck) open(wanted func(*request, string) (bool, error)) ([]Open, error) {
	entries, err := os.ReadDir(c.Runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // nothing was ever checked
	}
	if err != nil {
		return nil, err
	}
	var found []Open
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		if done, err := c.ended(entry.Name()); err != nil {
			return nil, err
		} else if done {
			continue
		}
		r, key, err := c.request(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue // cut off, or begun, before its request was written
		}
		if err != nil {
			return nil, err
		}
		if ok, err := wanted(r, key); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		requests := []*request{r}
		if len(r.Parts) > 0 {
			requests = nil
			for _, p := range r.Parts {
				if done, err := c.ended(p.Run); err != nil {
					return nil, err
				} else if done {
					continue
				}
				part, _, err := c.request(p.Run)
				if err != nil {
					return nil, err
				}
				part.Check = p.Check
				requests = append(requests, part)
			}
		}
		asked, err := c.locked(key + ".lock")
		if err != nil {
			return nil, err
		}
		for _, r := range requests {
			followed, err := c.locked(filepath.Join(r.Run, "client.lock"))
			if err != nil {
				return nil, err
			}
			if asked || followed {
				found = append(found, r.open())
			}
		}
	}
	return found, nil
}

func (c GoCheck) locked(name string) (bool, error) {
	held, err := project.Held(filepath.Join(c.Runs, name))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return held, err
}

// open asks the pool about a request that somebody follows.
func (r *request) open() Open {
	o := Open{Check: r.Check, Typed: r.Command != nil && r.Check == "", State: Sending, Since: r.Started}
	if r.Command != nil {
		o.On = r.Command.On
	}
	id, ok := r.acknowledged()
	if !ok {
		return o
	}
	state, err := poolState(id)
	switch {
	case err != nil && strings.Contains(err.Error(), "job not recorded"):
		o.State = Finishing // fetched, and removed from the pool
	case err != nil:
		o.State, o.Why = Unknown, "the pool of machines does not answer"
	case strings.HasPrefix(state, "running"):
		o.State = Starting
		log, _ := os.ReadFile(r.Log)
		if starts := jobStart.FindAllSubmatch(log, -1); starts != nil {
			o.State = Running
			if at, err := time.Parse(time.RFC3339, string(starts[len(starts)-1][1])); err == nil {
				o.Since = at
			}
		}
	case strings.HasPrefix(state, "queued"), strings.HasPrefix(state, "held ("):
		o.State = Waiting
		args := []string{"free"}
		if o.On != "" {
			args = append(args, o.On)
		}
		if free, err := exec.Command("offload", args...).Output(); err == nil {
			o.Why = r.room(string(free))
		}
	default:
		o.State = Finishing
	}
	return o
}

var freeRoom = regexp.MustCompile(`(?m)^(\w+): (\d+) of \d+ CPUs(?: and|,) (\d+) of \d+ MiB`)

// room reads what the pool says is free. The reason stays empty if a machine
// has room, because then the job is about to start, or if nothing can be read.
func (r *request) room(free string) string {
	need := 512
	if r.memory() == "2G" {
		need = 2048
	}
	mac := r.Command != nil && r.Command.On == "mac"
	var seen bool
	for _, m := range freeRoom.FindAllStringSubmatch(free, -1) {
		if (m[1] == "mac") != mac {
			continue
		}
		seen = true
		cpus, _ := strconv.Atoi(m[2])
		if memory, _ := strconv.Atoi(m[3]); cpus > 0 && memory >= need {
			return ""
		}
	}
	switch {
	case !seen:
		return ""
	case mac:
		return "the Mac has no room"
	}
	return "no Linux machine has room"
}
