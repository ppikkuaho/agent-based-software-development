package development

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed go-check.sh
var checkScript string

// GoCheck uses the verified Linux SDK and a local Go module proxy archive.
// A run owns its evidence, not the live ticket tree. The toolchain inputs
// are retained at their original locations, identified by digest. The same three
// values serve any other command: named inputs lie beside the SDK.
type GoCheck struct{ SDK, Modules, Runs string }

type Result struct {
	// Of a typed command only. The Go check has none of them.
	Command   *Command `json:",omitempty"`
	Exit      *int     `json:",omitempty"`
	LastLines []string `json:",omitempty"`
	// How far a check is that has no result yet. Its Outcome is "unfinished".
	State                                                    string   `json:",omitempty"`
	Recovered                                                bool     `json:",omitempty"`
	Storage                                                  *Storage `json:",omitempty"`
	Run, Revision, Tree, Operation, Inputs, Environment, Log string
	Started                                                  time.Time
	Duration                                                 time.Duration
	Outcome                                                  string
	Passed, Failed                                           int
	Failures                                                 []string
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Run always obtains an independent check for a train candidate.
func (c GoCheck) Run(w Workspace) (Result, error) { return c.start(w, nil, false) }

// Check is the worker operation. A shell timeout can leave the original
// job on the pool; collect that operation before considering a new launch.
// The zero Command is the Go check.
func (c GoCheck) Check(w Workspace, what Command) (Result, error) {
	if what.On == "" && len(what.Inputs)+len(what.Run) == 0 {
		return c.start(w, nil, true)
	}
	var once []string
	for _, name := range what.Inputs {
		if !slices.Contains(once, name) {
			once = append(once, name)
		}
	}
	what.Inputs = once
	return c.start(w, &what, true)
}

func (c GoCheck) start(w Workspace, what *Command, worker bool) (Result, error) {
	revision, err := w.Pin()
	if err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(c.Runs) {
		return Result{}, errors.New("absolute evidence directory required")
	}
	if what != nil {
		if _, err = c.inputs(what); err != nil {
			return Result{}, err
		}
	}
	if err = os.MkdirAll(c.Runs, 0700); err != nil {
		return Result{}, err
	}
	r := &request{Result: Result{Revision: revision, Command: what, Operation: "Linux Go build, vet and test ./...", Outcome: "unavailable"}}
	if what != nil {
		r.Operation = "command on any Linux machine"
		if what.On != "" {
			r.Operation = "command on " + what.On
		}
	}
	key := "gate"
	if worker {
		subject := []byte(w.Root + "\x00" + revision)
		if what != nil {
			data, err := json.Marshal(what)
			if err != nil {
				return Result{}, err
			}
			subject = append(append(subject, 0), data...)
		}
		key = fmt.Sprintf("check-%x", sha256.Sum256(subject))
		lock, err := lockCheck(filepath.Join(c.Runs, key+".lock"))
		if err != nil {
			return c.followed(key, revision, err)
		}
		defer lock.Close()
		prior, err := c.pending(key, revision)
		if err != nil {
			return Result{}, err
		}
		if prior != nil && prior.Stage != "" {
			if result, collected, err := c.resume(prior); collected || err != nil {
				return result, err
			}
		} else if prior != nil {
			r = prior // recorded, but cut off before anything was sent
		}
	}
	if r.Run == "" {
		dir, err := os.MkdirTemp(c.Runs, "run-")
		if err != nil {
			return Result{}, err
		}
		r.Run, r.Started = filepath.Base(dir), time.Now()
		if err = r.save(dir, key); err != nil {
			return Result{}, err
		}
	}
	dir := filepath.Join(c.Runs, r.Run)
	err = c.launch(w, dir, r, key, worker)
	return finish(dir, r.Result, err)
}

func finish(dir string, r Result, err error) (Result, error) {
	r.Duration = time.Since(r.Started)
	r.State = ""
	if err != nil {
		r.Outcome = "unavailable"
		r.Failures = append(r.Failures, err.Error())
	}
	// Do not publish a terminal result when only the collecting client
	// exited. The request and original log must remain discoverable.
	if errors.Is(err, errUncollected) {
		return r, err
	}
	return r, errors.Join(err, record(dir, r))
}

func record(dir string, r Result) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	// Presence of result.json means the whole result can be read. A kill
	// during the write must not hide an unfinished check from recovery.
	return written(dir, data, func(path string) error { return os.Link(path, filepath.Join(dir, "result.json")) })
}

// written puts the data in a file of its own before publish gives it a name.
func written(dir string, data []byte, publish func(path string) error) error {
	f, err := os.CreateTemp(dir, ".result-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return publish(f.Name())
}

// Result is the retained result of a run, or how far it is. The second asks
// the pool and changes nothing.
func (c GoCheck) Result(run string) (Result, error) {
	if !strings.HasPrefix(run, "run-") || filepath.Base(run) != run {
		return Result{}, errors.New("invalid run identifier")
	}
	data, err := os.ReadFile(filepath.Join(c.Runs, run, "result.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c.unfinished(run)
	}
	if err != nil {
		return Result{}, err
	}
	var r Result
	if err = json.Unmarshal(data, &r); err != nil {
		return Result{}, err
	}
	if r.Run != run {
		return Result{}, errors.New("run identity mismatch")
	}
	return r, nil
}

// PublishedPass corroborates an already published result against the inputs
// returned by the pool, not the SDK now installed. It cannot authorize reuse.
func (c GoCheck) PublishedPass(r Result, tree string) error {
	if r.Outcome != "pass" || r.Command != nil || r.Tree != tree || r.Inputs == "" {
		return errors.New("no passing gate for the published tree")
	}
	job, _, ok := strings.Cut(r.Environment, "\n")
	if !ok || !strings.HasPrefix(job, "dir-stage-") || filepath.Base(job) != job {
		return errors.New("missing gate job identity")
	}
	manifest, err := os.ReadFile(filepath.Join(c.Runs, r.Run, job, "out", "inputs.sha256"))
	if err != nil {
		return err
	}
	if string(manifest) != r.Inputs {
		return errors.New("gate inputs differ from the pool receipt")
	}
	return nil
}

// Passing requires the original run, the same source commit, the same check
// definition and the same additional inputs. Landing still checks its own tip.
func (c GoCheck) Passing(run, revision string) error {
	r, err := c.Result(run)
	if err != nil {
		return err
	}
	if r.Outcome != "pass" || r.Revision != revision {
		return fmt.Errorf("%s: %s for %s, expected a pass for %s", run, r.Outcome, r.Revision, revision)
	}
	if r.Command != nil {
		return fmt.Errorf("%s: a typed command, not the check that is required; run dev check", run)
	}
	return c.sameInputs(r)
}

var errChanged = errors.New("changed since the check was sent")

func (c GoCheck) sameInputs(r Result) error {
	script, err := os.ReadFile(filepath.Join(c.Runs, r.Run, "check.sh"))
	if err != nil {
		return err
	}
	if string(script) != r.script() {
		return fmt.Errorf("check definition %w", errChanged)
	}
	inputs, err := c.inputs(r.Command)
	if err != nil {
		return err
	}
	for _, in := range inputs {
		sum, err := digest(in.path)
		if err != nil {
			return err
		}
		if !strings.Contains(r.Inputs, sum+"  "+in.name+"\n") {
			return fmt.Errorf("check input %s %w", in.name, errChanged)
		}
	}
	return nil
}

func (r Result) script() string {
	if r.Command != nil {
		return commandScript
	}
	return checkScript
}

// A fresh offload repository gets a persistent snapshot. Send the large
// archives as job-only inputs, not repository files. Preserve the same
// check script, names and digest verification after the transport step.
var checkArchives = []string{"go.tar.gz", "modules.tar.gz", "source.tar"}

// staged are the files that may lie in archives: copies, or made for the job.
func (r *request) staged() []string {
	if r.Command != nil {
		return []string{r.Revision + ".pack"}
	}
	return checkArchives
}

func (r *request) archives() string {
	if r.JobInputs {
		return filepath.Join(filepath.Dir(r.Stage), "inputs")
	}
	return r.Stage // receipt created before job-only staging
}

// args is the job's command with the script it is, or was, sent with.
func (r *request) args(script string) []string {
	if r.Command != nil {
		return r.commandArgs(script)
	}
	if len(r.ToolNames) == 2 {
		// Pass names as arguments, never interpolate paths into a shell script.
		script = `mv -- "$OFFLOAD_INPUTS/$4" go.tar.gz
mv -- "$OFFLOAD_INPUTS/$5" modules.tar.gz
mv -- "$OFFLOAD_INPUTS/source.tar" .
` + script
	} else if r.JobInputs {
		script = `mv -- "$OFFLOAD_INPUTS"/{go.tar.gz,modules.tar.gz,source.tar} .
` + script
	}
	return append([]string{"bash", "-ec", script, "check", r.Format, r.Tree, strconv.FormatInt(r.Storage.ScratchMiB, 10)}, r.ToolNames...)
}

// Offload copies external inputs under their own basenames. Ordinary files
// need no extra local copy. Preserve the staged path for name collisions
// and links: the worker must receive archive bytes, not a local symlink.
func (c GoCheck) directNames() []string {
	sdk, modules := filepath.Base(c.SDK), filepath.Base(c.Modules)
	if sdk == modules || sdk == "source.tar" || modules == "source.tar" {
		return nil
	}
	for _, path := range []string{c.SDK, c.Modules} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || !filepath.IsAbs(path) {
			return nil
		}
	}
	return []string{sdk, modules}
}

func (c GoCheck) launch(w Workspace, dir string, r *request, key string, worker bool) (err error) {
	r.Format, err = git(w.Root, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	r.Tree, err = git(w.Root, "rev-parse", r.Revision+"^{tree}")
	if err != nil {
		return err
	}
	inputs, err := c.inputs(r.Command)
	if err != nil {
		return err
	}
	// Left by a process that was killed before it sent anything.
	stale, _ := filepath.Glob(filepath.Join(dir, "stage-*"))
	for _, path := range append(stale, filepath.Join(dir, "inputs")) {
		if err = os.RemoveAll(path); err != nil {
			return err
		}
	}
	r.Stage, err = os.MkdirTemp(dir, "stage-")
	if err != nil {
		return err
	}
	r.JobInputs = true
	archives := r.archives()
	if err = os.Mkdir(archives, 0700); err != nil {
		return errors.Join(err, os.Remove(r.Stage))
	}
	// Only the copied inputs are disposable. Keep the original directory on
	// an uncertain transport so offload can recover any receipt in place.
	disposable := true
	defer func() {
		if disposable {
			err = errors.Join(err, os.RemoveAll(r.Stage), os.RemoveAll(archives))
		} else if worker && err != nil {
			// An interrupted admission can lose the reply before offload
			// prints an ID. Only a terminal collection or a known failure
			// to start the client makes a fresh worker check safe.
			err = errors.Join(err, errUncollected)
		}
	}()
	copies := []input(nil)
	if r.Command == nil {
		if r.ToolNames = c.directNames(); r.ToolNames == nil {
			copies = inputs
		}
	} else if r.ToolNames = []string{"", inputs[0].name}; r.Command.On == "" {
		r.ToolNames = []string{inputs[0].name, inputs[1].name}
	}
	r.Storage = new(Storage)
	size, err := r.Storage.preflight(w.Root, r.Revision, dir, copies)
	if err != nil {
		return err
	}
	if err = r.Storage.room(); err != nil {
		return err
	}
	for i, in := range copies {
		path := filepath.Join(archives, in.name)
		if err = copyInput(in.path, path); err != nil {
			return err
		}
		inputs[i].path = path
	}
	if err = r.Storage.request(size, inputs); err != nil {
		return err
	}
	source := input{"source.tar", filepath.Join(archives, "source.tar")}
	if r.Command == nil {
		_, err = git(w.Root, "archive", "--format=tar", "--output="+source.path, r.Revision)
	} else {
		source.name = r.Revision + ".pack"
		source.path = filepath.Join(archives, source.name)
		err = pack(w.Root, r.Revision, source.path)
	}
	if err != nil {
		return err
	}
	r.Inputs = ""
	inputs = append(inputs, source)
	for _, in := range inputs {
		sum, err := digest(in.path)
		if err != nil {
			return err
		}
		r.Inputs += sum + "  " + in.name + "\n"
	}
	if err = os.WriteFile(filepath.Join(r.Stage, "inputs.sha256"), []byte(r.Inputs), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "check.sh"), []byte(r.script()), 0600); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "transport.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	r.Log = log.Name()
	// The client holds this lock itself. If this process is killed, the client
	// can live on, and only the lock shows when its last word is in the log.
	client, err := lockCheck(filepath.Join(dir, "client.lock"))
	if err != nil {
		return err
	}
	defer client.Close()
	var args []string
	if r.Command != nil && r.Command.On != "" {
		args = append(args, r.Command.On)
	}
	// An agent or the merge queue waits for this, which offload's default class is for.
	// Unstated, the memory is what a host has left, and one full host then made the pool refuse the job for all hosts
	// (2026-12-24).
	args = append(args, "--project", "gui2", "-n", "gui2-check", "--mem", r.memory(), "--wait-for-memory", "--disk", strconv.FormatInt(r.Storage.ScratchMiB, 10))
	for _, in := range inputs {
		args = append(args, "-i", in.path)
	}
	args = append(args, "--")
	cmd := exec.Command("offload", append(args, r.args(r.script())...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = r.Stage, log, log, []*os.File{client}
	if err = r.save(dir, key); err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	disposable = false
	client.Close()
	err = cmd.Wait()
	// Exit 0 and 1 follow a delivery. The job's own files say what they mean.
	if code := cmd.ProcessState.ExitCode(); code == 0 || code == 1 {
		err = nil
	} else {
		err = fmt.Errorf("offload: %w: %s", err, r.transport())
	}
	err = r.receive(err)
	disposable = err == nil || errors.Is(err, errPoolExit)
	return err
}

// memory is what the job asks for. 45 Go checks used at most 269 MiB. The pool
// lets a job use twice what it asked for. One that needs more is started again
// with twice the request on Linux, but ended for good on the Mac, so the
// request there leaves room for what cannot be tried again.
func (r *request) memory() string {
	if r.Command != nil && r.Command.On == "mac" {
		return "2G"
	}
	return "512M"
}

func copyInput(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
