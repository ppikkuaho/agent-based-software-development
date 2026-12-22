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
	"syscall"
	"time"
)

//go:embed go-check.sh
var checkScript string

// GoCheck uses the verified Linux SDK and a local Go module proxy archive.
// A run owns its evidence, not the live ticket tree. The toolchain inputs
// are retained at their original locations, identified by digest.
type GoCheck struct{ SDK, Modules, Runs string }

type Result struct {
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

func (c GoCheck) Run(w Workspace) (Result, error) {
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
	dir, err := os.MkdirTemp(c.Runs, "run-")
	if err != nil {
		return Result{}, err
	}
	r := Result{Run: filepath.Base(dir), Revision: revision, Started: time.Now(), Operation: "Linux Go build, vet and test ./...", Outcome: "unavailable"}
	err = c.run(w, dir, &r)
	r.Duration = time.Since(r.Started)
	if err != nil {
		r.Outcome = "unavailable"
		r.Failures = append(r.Failures, err.Error())
	}
	data, encodeErr := json.MarshalIndent(r, "", "  ")
	if encodeErr != nil {
		return r, encodeErr
	}
	return r, errors.Join(err, os.WriteFile(filepath.Join(dir, "result.json"), data, 0600))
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
	script, err := os.ReadFile(filepath.Join(c.Runs, run, "check.sh"))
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

func (c GoCheck) run(w Workspace, dir string, r *Result) error {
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
	// The staging directory holds only reproducible inputs. Keep the job's
	// receipts and logs in the run directory, including on transport failure.
	inputs := map[string]string{"go.tar.gz": c.SDK, "modules.tar.gz": c.Modules}
	// Include the actual pinned blob sizes before materializing the archive.
	listing, err := git(w.Root, "ls-tree", "-r", "--format=%(objectsize)", r.Revision)
	if err != nil {
		return err
	}
	var need int64
	for _, row := range strings.Fields(listing) {
		n, err := strconv.ParseInt(row, 10, 64)
		if err != nil {
			return errors.New("cannot stage non-blob inputs")
		}
		need += n
	}
	for _, path := range inputs {
		info, e := os.Stat(path)
		if e != nil {
			return e
		}
		need += info.Size()
	}
	var disk syscall.Statfs_t
	if err = syscall.Statfs(stage, &disk); err != nil {
		return err
	}
	if int64(disk.Bavail)*int64(disk.Bsize) < need {
		return errors.New("insufficient local staging storage")
	}
	archive := filepath.Join(stage, "source.tar")
	if _, err = git(w.Root, "archive", "--format=tar", "--output="+archive, r.Revision); err != nil {
		return err
	}
	for _, name := range []string{"go.tar.gz", "modules.tar.gz", "source.tar"} {
		path := filepath.Join(stage, name)
		if src, ok := inputs[name]; ok {
			if err = copyInput(src, path); err != nil {
				return err
			}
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
	log, err := os.Create(filepath.Join(dir, "transport.log"))
	if err != nil {
		return err
	}
	r.Log = log.Name()
	cmd := exec.Command("offload", "--project", "gui2", "--class", "verification", "-n", "gui2-check", "--", "bash", "-ec", checkScript, "check", format, r.Tree)
	cmd.Dir = stage
	cmd.Stdout = log
	cmd.Stderr = log
	runErr := cmd.Run()
	if err = log.Close(); err != nil {
		return err
	}
	if runErr != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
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
	if err = os.RemoveAll(stage); err != nil {
		return err
	}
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
