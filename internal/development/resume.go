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
	job, fetched := filepath.Join(dir, id), filepath.Join(r.Stage, "offload-jobs", id)
	switch {
	case r.delivered(job):
	case r.delivered(fetched):
		job = fetched
	case blocked != nil:
		return blocked
	default:
		if err = r.follow(id, job); err != nil {
			return err
		}
		if !r.delivered(job) {
			return errors.New("pool job not delivered yet")
		}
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
	var terminal error
	code, err := os.ReadFile(filepath.Join(job, "exit"))
	if errors.Is(err, os.ErrNotExist) {
		terminal = fmt.Errorf("%w: %s has no exit status", errPoolExit, id)
	} else if err != nil {
		return err
	} else if exit, e := strconv.Atoi(strings.TrimSpace(string(code))); e != nil {
		return e
	} else if exit < 0 {
		return fmt.Errorf("invalid pool exit %d", exit)
	} else if exit > 1 {
		terminal = fmt.Errorf("%w: %s exit %d", errPoolExit, id, exit)
	} else {
		result := r.Result
		if terminal = collect(job, exit, &result); terminal == nil && blocked != nil {
			return blocked
		}
		r.Result = result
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

// delivered reports whether everything an ended job left is in path. Offload
// writes exit, then moves the completely unpacked out into place in one step,
// and names path last. An exit above 1 needs no output. Anything less may be
// a transfer cut short, and following the job can still complete it.
func (r *request) delivered(path string) bool {
	code, _ := os.ReadFile(filepath.Join(path, "exit"))
	if exit, err := strconv.Atoi(strings.TrimSpace(string(code))); err == nil {
		if _, err = os.Stat(filepath.Join(path, "out")); err == nil || exit > 1 {
			return true
		}
	}
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Stage), "reconnect-*.log"))
	for _, name := range append(logs, r.Log) {
		if log, _ := os.ReadFile(name); strings.Contains(string(log), " -> "+path+"\n") {
			return true
		}
	}
	return false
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
