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
	"strconv"
	"strings"
	"time"
)

//go:embed go-check.sh
var checkScript string

// GoCheck uses the verified Linux SDK and a local Go module proxy archive.
// A run owns its evidence, not the live ticket tree. The toolchain inputs
// are retained at their original locations, identified by digest.
type GoCheck struct{ SDK, Modules, Runs string }

type Result struct {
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
func (c GoCheck) Run(w Workspace) (Result, error) { return c.start(w, false) }

// Check is the worker operation. A shell timeout can leave the original
// job on the pool; collect that operation before considering a new launch.
func (c GoCheck) Check(w Workspace) (Result, error) { return c.start(w, true) }

func (c GoCheck) start(w Workspace, worker bool) (Result, error) {
	revision, err := w.Pin()
	if err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(c.Runs) {
		return Result{}, errors.New("absolute evidence directory required")
	}
	if err = os.MkdirAll(c.Runs, 0700); err != nil {
		return Result{}, err
	}
	key := ""
	if worker {
		key = fmt.Sprintf("check-%x", sha256.Sum256([]byte(w.Root+"\x00"+revision)))
		lock, err := lockCheck(filepath.Join(c.Runs, key+".lock"))
		if err != nil {
			return Result{}, err
		}
		defer lock.Close()
		if r, found, e := c.interrupted(key, revision); found || e != nil {
			return r, e
		}
	}
	dir, err := os.MkdirTemp(c.Runs, "run-")
	if err != nil {
		return Result{}, err
	}
	r := Result{Run: filepath.Base(dir), Revision: revision, Started: time.Now(), Operation: "Linux Go build, vet and test ./...", Outcome: "unavailable"}
	err = c.run(w, dir, &r, key)
	return finish(dir, r, err)
}

func finish(dir string, r Result, err error) (Result, error) {
	r.Duration = time.Since(r.Started)
	if err != nil {
		r.Outcome = "unavailable"
		r.Failures = append(r.Failures, err.Error())
	}
	// Do not publish a terminal result when only the collecting client
	// exited. The request and original log must remain discoverable.
	if errors.Is(err, errUncollected) {
		return r, err
	}
	data, encodeErr := json.MarshalIndent(r, "", "  ")
	if encodeErr != nil {
		return r, encodeErr
	}
	// Presence of result.json means the whole result can be read. A kill
	// during the write must not hide an unfinished check from recovery.
	f, e := os.CreateTemp(dir, ".result-*")
	if e != nil {
		return r, errors.Join(err, e)
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	e = errors.Join(e, f.Close())
	if e == nil {
		e = os.Link(f.Name(), filepath.Join(dir, "result.json"))
	}
	return r, errors.Join(err, e)
}

func (c GoCheck) Result(run string) (Result, error) {
	if !strings.HasPrefix(run, "run-") || filepath.Base(run) != run {
		return Result{}, errors.New("invalid run identifier")
	}
	data, err := os.ReadFile(filepath.Join(c.Runs, run, "result.json"))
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
	if r.Outcome != "pass" || r.Tree != tree || r.Inputs == "" {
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
	return c.sameInputs(r)
}

func (c GoCheck) sameInputs(r Result) error {
	script, err := os.ReadFile(filepath.Join(c.Runs, r.Run, "check.sh"))
	if err != nil {
		return err
	}
	if string(script) != checkScript {
		return errors.New("check definition changed")
	}
	for name, path := range map[string]string{"go.tar.gz": c.SDK, "modules.tar.gz": c.Modules} {
		sum, err := digest(path)
		if err != nil {
			return err
		}
		if !strings.Contains(r.Inputs, sum+"  "+name+"\n") {
			return fmt.Errorf("check input changed: %s", name)
		}
	}
	return nil
}

// A fresh offload repository gets a persistent snapshot. Send the large
// archives as job-only inputs, not repository files. Preserve the same
// check script, names and digest verification after the transport step.
var checkArchives = [...]string{"go.tar.gz", "modules.tar.gz", "source.tar"}

func (r request) archives() string {
	if r.JobInputs {
		return filepath.Join(filepath.Dir(r.Stage), "inputs")
	}
	return r.Stage // receipt created before job-only staging
}

func (r request) checkArgs() []string {
	script := checkScript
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

func (c GoCheck) run(w Workspace, dir string, r *Result, key string) (err error) {
	format, err := git(w.Root, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	r.Tree, err = git(w.Root, "rev-parse", r.Revision+"^{tree}")
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, "stage-")
	if err != nil {
		return err
	}
	req := request{Stage: stage, Format: format, JobInputs: true, ToolNames: c.directNames()}
	archives := req.archives()
	if err = os.Mkdir(archives, 0700); err != nil {
		return errors.Join(err, os.Remove(stage))
	}
	inputs := map[string]string{"go.tar.gz": c.SDK, "modules.tar.gz": c.Modules}
	// Only the copied inputs are disposable. Keep the original directory on
	// an uncertain transport so offload can recover any receipt in place.
	disposable := true
	defer func() {
		if disposable {
			err = errors.Join(err, os.RemoveAll(stage), os.RemoveAll(archives))
		} else if key != "" && err != nil {
			// An interrupted admission can lose the reply before offload
			// prints an ID. Only a terminal collection or a known failure
			// to start the client makes a fresh worker check safe.
			err = errors.Join(err, errUncollected)
		}
	}()
	var storage Storage
	copies := inputs
	if req.ToolNames != nil {
		copies = nil
	}
	if err = storage.preflight(w.Root, r.Revision, dir, copies); err != nil {
		return err
	}
	r.Storage = &storage
	if err = storage.room(); err != nil {
		return err
	}
	archive := filepath.Join(archives, "source.tar")
	if _, err = git(w.Root, "archive", "--format=tar", "--output="+archive, r.Revision); err != nil {
		return err
	}
	for _, name := range checkArchives {
		path := filepath.Join(archives, name)
		if src, ok := inputs[name]; ok && req.ToolNames != nil {
			path = src
		} else if ok {
			if err = copyInput(src, path); err != nil {
				return err
			}
			inputs[name] = path
		}
		sum, e := digest(path)
		if e != nil {
			return e
		}
		r.Inputs += sum + "  " + name + "\n"
	}
	if err = os.WriteFile(filepath.Join(stage, "inputs.sha256"), []byte(r.Inputs), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "check.sh"), []byte(checkScript), 0600); err != nil {
		return err
	}
	if err = storage.request(archives, inputs); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "transport.log"))
	if err != nil {
		return err
	}
	r.Log = log.Name()
	req.Result = *r
	// An agent or the merge queue waits for this, which offload's default class is for.
	// The memory is offload's own default. Unstated, it is what a host has left, and one full host then made the pool
	// refuse the job for all hosts (2026-12-24).
	args := []string{"--project", "gui2", "-n", "gui2-check", "--mem", "2G", "--wait-for-memory", "--disk", strconv.FormatInt(storage.ScratchMiB, 10)}
	args = append(args, "-i", inputs["go.tar.gz"], "-i", inputs["modules.tar.gz"], "-i", archive)
	args = append(args, "--")
	cmd := exec.Command("offload", append(args, req.checkArgs()...)...)
	cmd.Dir = stage
	cmd.Stdout = log
	cmd.Stderr = log
	if key != "" {
		data, e := json.Marshal(req)
		if e == nil {
			e = os.WriteFile(filepath.Join(dir, key), data, 0600)
		}
		if e != nil {
			log.Close()
			return e
		}
	}
	runErr := cmd.Run()
	disposable = cmd.Process == nil
	if err = log.Close(); err != nil {
		return err
	}
	if runErr != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
		if cmd.Process != nil {
			if receipt := req.receive(runErr); errors.Is(receipt, errPoolExit) {
				disposable = true
				return receipt
			}
		}
		return runErr
	}
	jobs := filepath.Join(stage, "offload-jobs")
	entries, err := os.ReadDir(jobs)
	if err != nil {
		return errors.Join(runErr, err)
	}
	if len(entries) != 1 {
		return errors.New("ambiguous offload receipt")
	}
	job := filepath.Join(dir, entries[0].Name())
	if err = os.Rename(filepath.Join(jobs, entries[0].Name()), job); err != nil {
		return err
	}
	disposable = true
	return collect(job, cmd.ProcessState.ExitCode(), r)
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
