package development

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	// Several checks are one run with parts, each a run of its own.
	Parts []Part `json:",omitempty"`
	// Of a command only. The Go check has none of them, and only a command
	// that the project names has a name.
	Check   string   `json:",omitempty"`
	Command *Command `json:",omitempty"`
	Exit    *int     `json:",omitempty"`
	// What the job printed last.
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

	waits bool // unfinished, and for a machine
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

var errRunName = errors.New("invalid run identifier")

func validRun(run string) bool {
	return strings.HasPrefix(run, "run-") && filepath.Base(run) == run
}

// Result is the retained result of a run, or how far it is. The second asks
// the pool and changes nothing.
func (c GoCheck) Result(run string) (Result, error) {
	if !validRun(run) {
		return Result{}, errRunName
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

// returned checks a pass against the receipts the pool gave back.
func (c GoCheck) returned(r Result, tree string) error {
	if r.Tree != tree || r.Inputs == "" {
		return errors.New("not a check of the published tree")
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

func (c GoCheck) sameInputs(r Result) error {
	script, err := os.ReadFile(filepath.Join(c.Runs, r.Run, "check.sh"))
	if err != nil {
		return err
	}
	if string(script) != r.script() {
		return errors.New("check definition changed since the check was sent")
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
			return fmt.Errorf("check input %s changed since the check was sent", in.name)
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

func (c GoCheck) launch(ctx context.Context, w Workspace, dir string, r *request, key string, worker bool) (err error) {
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
	held, err := lockCheck(filepath.Join(dir, "client.lock"))
	if err != nil {
		return err
	}
	defer held.Close()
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
	if ctx.Err() != nil {
		return fmt.Errorf("not sent: %w", context.Cause(ctx))
	}
	cmd := client(ctx, append(args, r.args(r.script())...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = r.Stage, log, log, []*os.File{held}
	leave := cmd.Cancel
	cmd.Cancel = func() error {
		if _, ok := r.acknowledged(); !ok {
			return leave()
		}
		// The client is there already, so it is the quickest to deliver what the
		// job left, unless its log shows that nothing will come. If it does not,
		// or this fails, the job is stopped and collected below.
		if _, err := r.end(); err == nil && r.terminated() != nil {
			return leave()
		}
		return nil
	}
	if err = r.save(dir, key); err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	disposable = false
	held.Close()
	err = cmd.Wait()
	// Exit 0 and 1 follow a delivery. The job's own files say what they mean.
	if code := cmd.ProcessState.ExitCode(); code == 0 || code == 1 {
		err = nil
	} else {
		err = fmt.Errorf("offload: %w: %s", err, r.transport())
	}
	if !worker && ctx.Err() == nil {
		// A lost connection does not end the job. A worker repeats its command,
		// but nobody repeats this one, so go on with the job here.
		err = nil
	}
	err = r.receive(ctx, err)
	if err != nil && !worker {
		reason := err
		if ctx.Err() != nil {
			reason = context.Cause(ctx)
		}
		if !errors.Is(err, errPoolExit) {
			// Nobody will collect this job. It must not hold a machine, and its
			// input must not stay on the pool's server.
			err = r.stop(reason)
		} else if id, _ := r.acknowledged(); r.stopped {
			err = r.fate(id, reason, err)
		}
	}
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
