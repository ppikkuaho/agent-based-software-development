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
	"time"
)

var errUncollected = errors.New("pool delivery unresolved; repeat the same command to go on with this check")

// A check request is evidence in its own run, not a second job queue. The
// pool owns execution. The local lock serializes recovery for this checkout
// and revision only; it is not evidence that a remote command has stopped.
type request struct {
	Result
	Stage, Format string
	ToolNames     []string `json:",omitempty"`
	JobInputs     bool     `json:",omitempty"`
}

// save records the request in its run. Without a Stage nothing was sent yet.
func (r *request) save(dir, key string) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return written(dir, data, func(path string) error { return os.Rename(path, filepath.Join(dir, key)) })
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

// pending is the unfinished run of this very request, if there is one.
func (c GoCheck) pending(key, revision string) (*request, error) {
	entries, err := os.ReadDir(c.Runs)
	if err != nil {
		return nil, err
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
			return nil, e
		}
		data, e := os.ReadFile(filepath.Join(dir, key))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		var req request
		if e = json.Unmarshal(data, &req); e != nil {
			return nil, e
		}
		if pending != nil || req.Run != entry.Name() || req.Revision != revision || req.Stage != "" && (filepath.Dir(req.Stage) != dir || !strings.HasPrefix(filepath.Base(req.Stage), "stage-") ||
			req.Log != filepath.Join(dir, "transport.log")) {
			return nil, errors.New("ambiguous interrupted check; inspect the original runs")
		}
		pending = &req
	}
	return pending, nil
}

// resume collects a request that was sent. It reports false if the request
// had to be given up, and a new one may be sent.
func (c GoCheck) resume(r *request) (Result, bool, error) {
	dir := filepath.Dir(r.Stage)
	err := c.sameInputs(r.Result)
	if errors.Is(err, errChanged) {
		// Sent by an earlier build, or with other inputs. It can no longer
		// become a pass of what is asked now, and must not stand in its way.
		if id, e := r.job(); e == nil {
			exec.Command("offload", "stop", id).Run() // else it ends by itself
		}
		r.Outcome = "unavailable"
		r.Failures = append(r.Failures, "given up: "+err.Error())
		r.Duration = time.Since(r.Started)
		return Result{}, false, record(dir, r.Result)
	}
	if err = r.receive(err); err != nil && !errors.Is(err, errPoolExit) {
		r.Outcome = "unavailable"
		return r.Result, true, fmt.Errorf("inspect interrupted %s: %w", r.Run, err)
	}
	r.Recovered = true
	result, err := finish(dir, r.Result, err)
	return result, true, err
}

// followed answers a repeat while another process holds the request's lock.
func (c GoCheck) followed(key, revision string, locked error) (Result, error) {
	r, err := c.pending(key, revision)
	if err != nil || r == nil {
		return Result{}, errors.Join(locked, err)
	}
	result, err := c.Result(r.Run)
	if err != nil {
		return Result{}, errors.Join(locked, err)
	}
	return result, fmt.Errorf("%s is already followed by another process; see dev result %s", r.Run, r.Run)
}

// unfinished says how far a run without a result is.
func (c GoCheck) unfinished(run string) (Result, error) {
	dir := filepath.Join(c.Runs, run)
	names, err := filepath.Glob(filepath.Join(dir, "check-*"))
	if err != nil {
		return Result{}, err
	}
	name := filepath.Join(dir, "gate")
	if len(names) == 1 {
		name = names[0]
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return Result{}, err
	}
	var r request
	if err = json.Unmarshal(data, &r); err != nil {
		return Result{}, err
	}
	if r.Run != run {
		return Result{}, errors.New("run identity mismatch")
	}
	r.Outcome, r.Duration = "unfinished", time.Since(r.Started)
	r.State = r.progress()
	return r.Result, nil
}

var jobStart = regexp.MustCompile(`(?m)^offload: start ([0-9T:+-]+) on (.+)$`)

func (r *request) progress() string {
	if r.Stage == "" {
		return "not sent yet"
	}
	if _, err := os.Stat(filepath.Dir(r.Stage)); err != nil {
		return err.Error()
	}
	id, ok := r.acknowledged()
	if !ok {
		return "not sent yet, or not confirmed by the pool: " + r.transport()
	}
	state, err := poolState(id)
	if err != nil {
		return fmt.Sprintf("sent as %s; its state is unknown: %v", id, err)
	}
	place := "any Linux machine"
	if r.Command != nil && r.Command.On != "" {
		place = r.Command.On
	}
	if strings.HasPrefix(state, "running") {
		log, _ := os.ReadFile(r.Log)
		starts := jobStart.FindAllSubmatch(log, -1)
		if starts == nil { // the client that wrote this log has gone
			log, _ = exec.Command("offload", "log", id).Output()
			starts = jobStart.FindAllSubmatch(log, -1)
		}
		if starts == nil {
			return "starting on a machine: " + state
		}
		last := starts[len(starts)-1]
		state = fmt.Sprintf("running since %s on %s", last[1], last[2])
		if place == "mac" {
			state += ", unless the pool has paused it while the Mac is in use"
		}
		return state
	}
	if strings.HasPrefix(state, "queued") || strings.HasPrefix(state, "held (") {
		free := []string{"free"}
		if place == "mac" {
			free = append(free, place)
		}
		room, _ := exec.Command("offload", free...).Output()
		return strings.TrimSuffix(fmt.Sprintf("waiting for %s: %s; %s", place, state, strings.Join(lastLines(string(room), 4), "; ")), "; ")
	}
	return "ended in the pool (" + state + "), not collected yet; repeat the same command"
}

// poolState is the pool's own word for the job, for example "queued".
func poolState(id string) (string, error) {
	out, err := exec.Command("offload", "status", id).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if state, ok := strings.CutPrefix(line, id+" "); ok {
			return state, nil
		}
	}
	return "", errors.New("offload status does not name the job")
}

// offload prints the assigned ID before following job output. Never take
// an ID from a tool diagnostic or infer one from the last job on the pool.
var issuedJob = regexp.MustCompile(`(?m)^offload: (dir-stage-[0-9]+-[0-9a-f]+-gui2-check-[0-9]+-[0-9]+-[0-9a-f]+) on `)

var errPoolExit = errors.New("pool job ended without a check verdict")

func (r *request) acknowledged() (string, bool) {
	log, _ := os.ReadFile(r.Log)
	matches := issuedJob.FindAllSubmatch(log, -1)
	if len(matches) != 1 || !strings.HasPrefix(string(matches[0][1]), "dir-"+filepath.Base(r.Stage)+"-") {
		return "", false
	}
	return string(matches[0][1]), true
}

// transport is the last thing the client said, which is why it gave up.
func (r *request) transport() string {
	log, _ := os.ReadFile(r.Log)
	if last := lastLines(string(log), 1); last != nil {
		return last[0]
	}
	return "the client said nothing"
}

// job is the pool's job for this request. A client that was refused, or
// killed before it could print the ID, leaves none in the log. The ID begins
// with the name of the stage, which is this run's alone, so the pool's own
// list settles whether there is a job. The client must have ended.
func (r *request) job() (string, error) {
	if id, ok := r.acknowledged(); ok {
		return id, nil
	}
	out, err := exec.Command("offload", "list").Output()
	if err != nil {
		return "", fmt.Errorf("no unique pool job acknowledgement, and the pool's list cannot be read: %w", err)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if id, _, _ := strings.Cut(line, "\t"); strings.HasPrefix(id, "dir-"+filepath.Base(r.Stage)+"-") {
			found = append(found, id)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("%w: the pool has no job of this run, so nothing runs: %s", errPoolExit, r.transport())
	case 1:
		// Staged but perhaps not submitted. This lets offload finish that; it
		// never submits a job twice.
		_, err = poolState(found[0])
		return found[0], err
	}
	return "", errors.New("several pool jobs for one run; inspect them")
}

// A fetched exit is a pool fact even when the SDK has since changed. Only
// reconnect or reuse a product verdict with the original inputs. Never turn
// the collecting client's own exit into evidence that the remote job ended.
func (r *request) receive(blocked error) error {
	client, err := os.OpenFile(filepath.Join(filepath.Dir(r.Stage), "client.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer client.Close()
	if err = syscall.Flock(int(client.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	id, err := r.job()
	if err != nil {
		return err
	}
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
			if state, e := poolState(id); e == nil && strings.HasPrefix(state, "absent") {
				return fmt.Errorf("%w: the pool has lost %s: %s", errPoolExit, id, state)
			}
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
	script, err := os.ReadFile(filepath.Join(dir, "check.sh"))
	if err != nil {
		return err
	}
	if m.ID != id || m.Repo != r.Stage || r.Storage == nil || (len(r.ToolNames) != 0 && (len(r.ToolNames) != 2 || !r.JobInputs)) ||
		!slices.Equal(m.Argv, r.args(string(script))) {
		return errors.New("different pool operation")
	}
	var terminal error
	code, err := os.ReadFile(filepath.Join(job, "exit"))
	if errors.Is(err, os.ErrNotExist) {
		terminal = fmt.Errorf("%w: %s has no exit status: %s", errPoolExit, id, r.ending(id))
	} else if err != nil {
		return err
	} else if exit, e := strconv.Atoi(strings.TrimSpace(string(code))); e != nil {
		return e
	} else if exit < 0 {
		return fmt.Errorf("invalid pool exit %d", exit)
	} else if exit > 1 {
		terminal = fmt.Errorf("%w: %s exit %d: %s", errPoolExit, id, exit, r.transport())
	} else {
		result := r.Result
		if r.Command != nil {
			terminal = collectCommand(job, &result)
		} else {
			terminal = collect(job, exit, &result)
		}
		if terminal == nil && blocked != nil {
			return blocked
		}
		r.Result = result
	}
	if r.Command != nil && r.Log != filepath.Join(dir, "transport.log") {
		r.Log = filepath.Join(dir, id, "job.log")
	}
	if job != filepath.Join(dir, id) {
		if err = os.Rename(job, filepath.Join(dir, id)); err != nil {
			return err
		}
	}
	// The original client may already have removed staging. Only discard
	// reproducible files matching this exact request, never transport records.
	for _, name := range r.staged() {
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

// ending is the pool's word on a job that ended without an exit status, for
// example that it was removed for its use of memory.
func (r *request) ending(id string) string {
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Stage), "reconnect-*.log"))
	for _, name := range append(logs, filepath.Join(filepath.Dir(r.Stage), "transport.log")) {
		log, _ := os.ReadFile(name)
		for _, line := range strings.Split(string(log), "\n") {
			said, ok := strings.CutPrefix(line, "offload: "+id+" ")
			if state, _, delivered := strings.Cut(said, " -> "); ok && delivered {
				if strings.Contains(state, "start budget") {
					state += "; the pool starts a job again when it lacked memory or lost its machine"
				}
				return state
			}
		}
	}
	return "no reason given"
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
