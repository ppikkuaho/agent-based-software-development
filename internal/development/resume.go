package development

import (
	"context"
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

	stopped bool // the pool has confirmed the end of its job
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
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		time.Sleep(50 * time.Millisecond) // The watcher may only be asking.
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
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

// resume collects a request that was sent, whatever has changed since: what
// counts for today's definition and inputs is asked of its result.
func (c GoCheck) resume(ctx context.Context, r *request) (Result, error) {
	err := r.receive(ctx, nil)
	if err != nil && !errors.Is(err, errPoolExit) {
		r.Outcome = "unavailable"
		return r.Result, fmt.Errorf("inspect interrupted %s: %w", r.Run, err)
	}
	r.Recovered = true
	return finish(filepath.Dir(r.Stage), r.Result, err)
}

// end has the pool stop the job. offload stop returns when the job has ended,
// and succeeds too if it had ended before.
func (r *request) end() (string, error) {
	id, err := r.find()
	if err != nil || r.stopped {
		return id, err
	}
	if said, err := exec.Command("offload", "stop", id).CombinedOutput(); err != nil {
		return id, fmt.Errorf("offload stop %s: %w: %s", id, err, strings.TrimSpace(string(said)))
	}
	r.stopped = true
	return id, nil
}

// stop ends the job of a request that nobody goes on with, and whose client
// has gone, and collects what the job left.
func (r *request) stop(reason error) error {
	id, err := r.end()
	if errors.Is(err, errPoolExit) {
		return fmt.Errorf("%w: %w; the pool has no job of this run", errPoolExit, reason)
	}
	if err != nil {
		return fmt.Errorf("not collected, because %w; its job may still run: %w", reason, err)
	}
	if lines := r.terminated(); lines != nil {
		r.LastLines = lines
		return wasStopped(id, reason)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = r.receive(ctx, nil)
	if log := filepath.Join(filepath.Dir(r.Stage), id, "job.log"); exists(log) {
		r.Log = log // The client's own ends with its word that the job keeps running.
	}
	return r.fate(id, reason, err)
}

func wasStopped(id string, reason error) error {
	return fmt.Errorf("%w: %s was stopped, because %w", errPoolExit, id, reason)
}

// The pool's start script writes this, and only if the pool ended its command.
var terminated = regexp.MustCompile(`(?m)^offload: stopped by SIGTERM .*$`)

// terminated is the end of what a job printed that was stopped while it ran.
// Such a job returns no files, so this spares the time to ask for them.
func (r *request) terminated() []string {
	log, _ := os.ReadFile(r.Log)
	// The pool can start a job again, and the log keeps every start.
	starts := jobStart.FindAllIndex(log, -1)
	if !r.stopped || starts == nil {
		return nil
	}
	log = log[starts[len(starts)-1][0]:]
	at := terminated.FindIndex(log)
	if at == nil {
		return nil
	}
	return lastLines(string(log[:at[1]]), 20)
}

// fate tells a job that was stopped from one that had ended by itself, from
// what was collected. No error means that the check has an outcome of its own.
func (r *request) fate(id string, reason, err error) error {
	ended := errors.Is(err, errPoolExit)
	if err == nil || ended && exists(filepath.Join(filepath.Dir(r.Stage), id, "exit")) {
		return err
	}
	if state := r.ending(id); ended && strings.HasPrefix(state, "removed") && !strings.Contains(state, "unknown to the scheduler") {
		return wasStopped(id, reason)
	}
	return fmt.Errorf("%w: %w; %s does not run any more, but the pool does not say whether it was stopped or had ended by itself: %w", errPoolExit, reason, id, err)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// client is the pool's client. At the end of ctx it is asked to end, as from
// a shell: it then leaves its job to the pool and says so.
func client(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "offload", args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 30 * time.Second
	return cmd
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

// request reads what was recorded when the run began, and under which key.
func (c GoCheck) request(run string) (*request, string, error) {
	dir := filepath.Join(c.Runs, run)
	found, err := filepath.Glob(filepath.Join(dir, "check-*"))
	if err != nil {
		return nil, "", err
	}
	name := filepath.Join(dir, "gate")
	if len(found) == 1 {
		name = found[0]
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, "", err
	}
	var r request
	if err = json.Unmarshal(data, &r); err != nil {
		return nil, "", err
	}
	if r.Run != run {
		return nil, "", errors.New("run identity mismatch")
	}
	return &r, filepath.Base(name), nil
}

// unfinished says how far a run without a result is.
func (c GoCheck) unfinished(run string) (Result, error) {
	r, _, err := c.request(run)
	if err != nil {
		return Result{}, err
	}
	f, err := c.failing(run)
	if err != nil {
		return Result{}, err
	}
	if len(r.Parts) > 0 {
		if r.Result, err = c.unfinishedSet(r.Result); err != nil {
			return Result{}, err
		}
	} else {
		r.Outcome, r.Duration = "unfinished", time.Since(r.Started)
		r.State, r.waits = r.progress()
	}
	if f.Error != "" {
		r.State += fmt.Sprintf("; the last attempt to collect it failed at %s: %s", f.Last.Format(time.RFC3339), f.Error)
	}
	return r.Result, nil
}

// progress words a reading for dev result and the gate, and says whether the
// check waits for a machine. The pool reports a paused job on the Mac as
// running, so that may be a wait too.
func (r *request) progress() (string, bool) {
	o, place := r.reading(NewPool(context.Background())), r.Command.place()
	since := ""
	if !o.Started.IsZero() {
		since = fmt.Sprintf(" since %s on %s", o.Started.Format(time.RFC3339), o.Machine)
	}
	switch o.State {
	case Unsent:
		return o.State, false
	case Sending:
		return "not sent yet, or not confirmed by the pool: " + o.said, false
	case Unknown:
		said := "sent to " + place
		if o.job != "" {
			said += " as " + o.job
		}
		if since != "" {
			said += "; it ran" + since
		}
		return said + "; the pool does not answer: " + o.said, true
	case Starting:
		return o.State + ": " + o.pool, place == "mac"
	case Running:
		if since == "" {
			since = ", but its log with the time of its start cannot be read"
		}
		if place == "mac" {
			return o.State + since + ", unless the pool has paused it while the Mac is in use", true
		}
		return o.State + since, false
	case Waiting:
		return strings.TrimSuffix(fmt.Sprintf("waiting for %s: %s; %s", place, o.pool, strings.Join(lastLines(o.said, 4), "; ")), "; "), true
	}
	return "ended in the pool (" + o.pool + "), not collected yet; if nothing follows it, repeat the same command", false
}

// poolState is the pool's own word for the job, for example "queued".
func poolState(ctx context.Context, id string) (string, error) {
	out, err := ask(ctx, "status", id)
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
func (r *request) job(ctx context.Context) (string, error) {
	id, err := r.find()
	if _, ok := r.acknowledged(); err == nil && !ok && ctx.Err() == nil {
		// Staged but perhaps not submitted. This lets offload finish that; it
		// never submits a job twice.
		_, err = poolState(context.Background(), id)
	}
	return id, err
}

func (r *request) find() (string, error) {
	if id, ok := r.acknowledged(); ok {
		return id, nil
	}
	id, _, err := r.listed(context.Background())
	return id, err
}

// listed finds the job in the pool's own list, with its state.
func (r *request) listed(ctx context.Context) (id, state string, err error) {
	out, err := ask(ctx, "list")
	if err != nil {
		return "", "", fmt.Errorf("no unique pool job acknowledgement, and the pool's list cannot be read: %w", err)
	}
	var found [][]string
	for _, line := range strings.Split(string(out), "\n") {
		if row := strings.Split(line, "\t"); len(row) > 2 && strings.HasPrefix(row[0], "dir-"+filepath.Base(r.Stage)+"-") {
			found = append(found, row)
		}
	}
	switch len(found) {
	case 0:
		return "", "", fmt.Errorf("%w: the pool has no job of this run, so nothing runs: %s", errPoolExit, r.transport())
	case 1:
		return found[0][0], found[0][2], nil
	}
	return "", "", errors.New("several pool jobs for one run; inspect them")
}

// receive reads what the job left, and follows the job for it unless blocked.
// A fetched exit is a pool fact even when the SDK has since changed. Never turn
// the collecting client's own exit into evidence that the remote job ended.
func (r *request) receive(ctx context.Context, blocked error) error {
	held, err := os.OpenFile(filepath.Join(filepath.Dir(r.Stage), "client.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer held.Close()
	if err = syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	id, err := r.job(ctx)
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
		if err = r.follow(ctx, id, job); err != nil {
			if state, e := poolState(context.Background(), id); e == nil && strings.HasPrefix(state, "absent") {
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
	said, _ := os.ReadFile(filepath.Join(job, "job.log"))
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
		last := r.transport()
		if lines := lastLines(string(said), 1); lines != nil {
			last = lines[0]
		}
		terminal = fmt.Errorf("%w: %s exit %d: %s", errPoolExit, id, exit, last)
	} else {
		result := r.Result
		if r.Command != nil {
			terminal = collectCommand(job, &result)
		} else {
			terminal = collect(job, exit, &result)
		}
		r.Result = result
	}
	if r.LastLines == nil {
		r.LastLines = lastLines(string(said), 20)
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

// reconnects are the logs of the clients that followed the job after its first.
func (r *request) reconnects() []string {
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Stage), "reconnect-*.log"))
	return logs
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

func (r *request) follow(ctx context.Context, id, job string) error {
	dir := filepath.Dir(job)
	var f *os.File
	steps := [][]string{{"log", id, "-f"}, {"fetch", id, "--output", job}}
	if r.stopped {
		steps = steps[1:] // It has ended.
	}
	for _, args := range steps {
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
		cmd := client(ctx, args...)
		cmd.Dir = dir
		cmd.Stdout = f
		cmd.Stderr = f
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("offload %s: %w (see %s)", args[0], err, f.Name())
		}
	}
	return nil
}
