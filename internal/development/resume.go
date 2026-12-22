package development

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

var errUncollected = errors.New("pool delivery unresolved; repeat dev check to inspect the same operation")

// A check request is evidence in its own run, not a second job queue. The
// pool owns execution. The local lock serializes recovery for this checkout
// and revision only; it is not evidence that a remote command has stopped.
type request struct {
	Result
	Stage, Format string
	ToolNames     []string `json:",omitempty"`
	JobInputs     bool     `json:",omitempty"`
}

func lockCheck(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("check already owned or lock unavailable: %w", err)
	}
	return f, nil
}

func (c GoCheck) interrupted(key, revision string) (Result, bool, error) {
	entries, err := os.ReadDir(c.Runs)
	if err != nil {
		return Result{}, false, err
	}
	var pending *request
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		dir := filepath.Join(c.Runs, entry.Name())
		if _, e := os.Stat(filepath.Join(dir, "result.json")); e == nil {
			continue
		} else if !errors.Is(e, os.ErrNotExist) {
			return Result{}, false, e
		}
		data, e := os.ReadFile(filepath.Join(dir, key))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return Result{}, false, e
		}
		var req request
		if e = json.Unmarshal(data, &req); e != nil {
			return Result{}, false, e
		}
		if pending != nil || req.Run != entry.Name() || req.Revision != revision ||
			filepath.Dir(req.Stage) != dir || !strings.HasPrefix(filepath.Base(req.Stage), "stage-") ||
			req.Log != filepath.Join(dir, "transport.log") {
			return Result{}, false, errors.New("ambiguous interrupted check; inspect the original runs")
		}
		pending = &req
	}
	if pending == nil {
		return Result{}, false, nil
	}
	err = pending.receive(c.sameInputs(pending.Result))
	if err != nil && !errors.Is(err, errPoolExit) {
		pending.Outcome = "unavailable"
		return pending.Result, true, fmt.Errorf("inspect interrupted %s: %w", pending.Run, err)
	}
	pending.Recovered = true
	r, err := finish(filepath.Dir(pending.Stage), pending.Result, err)
	return r, true, err
}

// offload prints the assigned ID before following job output. Never take
// an ID from a tool diagnostic or infer one from the last job on the pool.
var issuedJob = regexp.MustCompile(`(?m)^offload: (dir-stage-[0-9]+-[0-9a-f]+-gui2-check-[0-9]+-[0-9]+-[0-9a-f]+) on `)

var errPoolExit = errors.New("pool job ended without a check verdict")

// A fetched exit is a pool fact even when the SDK has since changed. Only
// reconnect or reuse a product verdict with the original inputs. Never turn
// the collecting client's own exit into evidence that the remote job ended.
func (r *request) receive(blocked error) error {
	log, err := os.ReadFile(r.Log)
	if err != nil {
		return err
	}
	matches := issuedJob.FindAllSubmatch(log, -1)
	if len(matches) != 1 || !strings.HasPrefix(string(matches[0][1]), "dir-"+filepath.Base(r.Stage)+"-") {
		return errors.New("no unique pool job acknowledgement; inspect the original transport log")
	}
	id := string(matches[0][1])
	dir := filepath.Dir(r.Stage)
	// The first process may have fetched already, even if it did not finish
	// the local result. Do not fetch over an existing or partial receipt.
	job := filepath.Join(dir, id)
	if _, err = os.Stat(job); errors.Is(err, os.ErrNotExist) {
		fetched := filepath.Join(r.Stage, "offload-jobs", id)
		// Offload writes exit before unpacking the output archive. For a
		// possible product result, keep following a partially fetched job.
		code, e := os.ReadFile(filepath.Join(fetched, "exit"))
		if e == nil {
			switch strings.TrimSpace(string(code)) {
			case "0", "1":
				_, e = os.Stat(filepath.Join(fetched, "out", "check.exit"))
			}
		}
		if e == nil {
			job = fetched
		} else if errors.Is(e, os.ErrNotExist) {
			if blocked != nil {
				return blocked
			}
			if err = r.follow(id, job); err != nil {
				return err
			}
		} else {
			return e
		}
	} else if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(job, "meta.json"))
	if err != nil {
		return err
	}
	var m struct {
		ID, Repo string
		Argv     []string
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return err
	}
	if m.ID != id || m.Repo != r.Stage || r.Storage == nil || (len(r.ToolNames) != 0 && (len(r.ToolNames) != 2 || !r.JobInputs)) ||
		!slices.Equal(m.Argv, r.checkArgs()) {
		return errors.New("different pool operation")
	}
	code, err := os.ReadFile(filepath.Join(job, "exit"))
	if err != nil {
		return err
	}
	exit, err := strconv.Atoi(strings.TrimSpace(string(code)))
	if err != nil {
		return err
	}
	if exit < 0 {
		return fmt.Errorf("invalid pool exit %d", exit)
	}
	var terminal error
	if exit > 1 {
		terminal = fmt.Errorf("%w: %s exit %d", errPoolExit, id, exit)
	} else {
		if blocked != nil {
			return blocked
		}
		if err = collect(job, exit, &r.Result); err != nil {
			return err
		}
	}
	if job != filepath.Join(dir, id) {
		if err = os.Rename(job, filepath.Join(dir, id)); err != nil {
			return err
		}
	}
	// The original client may already have removed staging. Only discard
	// reproducible files matching this exact request, never transport records.
	for _, name := range checkArchives {
		path := filepath.Join(r.archives(), name)
		sum, e := digest(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		if !strings.Contains(r.Inputs, sum+"  "+name+"\n") {
			return errors.New("unexpected staged input; retain for inspection")
		}
		if e = os.Remove(path); e != nil {
			return e
		}
	}
	return terminal
}

func (r *request) follow(id, job string) error {
	dir := filepath.Dir(job)
	var f *os.File
	for _, args := range [][]string{{"log", id, "-f"}, {"fetch", id, "--output", job}} {
		// The previous preflight may be old; even following the log can
		// outlast available room. The inputs already occupy their space.
		var storage Storage
		if err := storage.measure(dir); err != nil {
			return err
		}
		if err := storage.room(); err != nil {
			return err
		}
		if f == nil {
			var err error
			f, err = os.CreateTemp(dir, "reconnect-*.log")
			if err != nil {
				return err
			}
			defer f.Close()
		}
		cmd := exec.Command("offload", args...)
		cmd.Dir = dir
		cmd.Stdout = f
		cmd.Stderr = f
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("offload %s: %w (see %s)", args[0], err, f.Name())
		}
	}
	return nil
}
