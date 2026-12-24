package merging

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"gui2/internal/work"
)

const limit = 3 * time.Minute

// definition is one check of pipeline.json. Without Uses it gets every file.
type definition struct {
	Run          string
	Uses, Inputs []string
}

var errNoChecks = errors.New(`name the project's checks in pipeline.json: {"fast": {"NAME": {"run": "COMMAND", "uses": ["PATH"]}}}`)

// pipeline is what pipeline.json says.
type pipeline struct {
	Fast  map[string]definition
	Build string
	Long  map[string]longTest
}

// pipeline reads what the commit itself names. A wrong is what is wrong with it.
func (m Merger) pipeline(commit string) (p pipeline, wrong, err error) {
	names, err := m.git("ls-tree", "--name-only", commit, "--", "pipeline.json", "go.mod")
	if err != nil {
		return p, nil, err
	}
	files := strings.Fields(names)
	if !slices.Contains(files, "pipeline.json") {
		if !slices.Contains(files, "go.mod") {
			return p, errNoChecks, nil
		}
		p.Fast = map[string]definition{"go": {Run: "go vet ./... && go test -count=1 ./..."}}
		return p, nil, nil
	}
	text, err := m.git("show", commit+":pipeline.json")
	if err != nil {
		return p, nil, err
	}
	if wrong = json.Unmarshal([]byte(text), &p); wrong != nil {
		return p, fmt.Errorf("pipeline.json: %w", wrong), nil
	}
	if len(p.Fast) == 0 {
		return p, errNoChecks, nil
	}
	for name, d := range p.Fast {
		if d.Run == "" || !plain(name) {
			return p, fmt.Errorf("pipeline.json: check %q needs a name without / and a command in run", name), nil
		}
		for _, input := range d.Inputs {
			if !plain(input) {
				return p, fmt.Errorf("pipeline.json: %q is not the name of an input", input), nil
			}
		}
	}
	for name, l := range p.Long {
		if l.Run == "" || !plain(name) || name == build {
			return p, fmt.Errorf("pipeline.json: long test %q needs a name without / that is not %s, and a command in run", name, build), nil
		}
		if _, err := l.every(); err != nil {
			return p, fmt.Errorf(`pipeline.json: every of long test %q is "merge" or a time like "24h"`, name), nil
		}
	}
	return p, nil, nil
}

// plain says that a name can be that of a file in a folder of ours.
func plain(name string) bool { return name == filepath.Base(name) && !strings.HasPrefix(name, ".") }

type outcome struct {
	name, output string
	passed       bool
	mainFails    string // the output of main alone, if it does not pass either
	seconds      float64
	err          error
}

// check runs the checks of the joined commit side by side. An answer without
// an outcome means that all have passed. broken has, by the name of a pass,
// the output of what this process has seen fail on main alone.
func (m Merger) check(joined, main, output string, seconds map[string]float64, broken map[string]string) (work.MergeAnswer, error) {
	var none work.MergeAnswer
	of, wrong, err := m.pipeline(joined)
	if err != nil {
		return none, err
	}
	if wrong != nil {
		return refused(wrong.Error()), nil
	}
	onMain, _, err := m.pipeline(main)
	if err != nil {
		return none, err
	}
	checks := of.Fast
	names := slices.Sorted(maps.Keys(checks))
	results := make([]outcome, len(names))
	var known sync.Mutex // guards broken
	var all sync.WaitGroup
	for i, name := range names {
		all.Add(1)
		go func() {
			defer all.Done()
			r := &results[i]
			*r = outcome{name: name, output: filepath.Join(output, name+".log")}
			var key string
			if key, r.err = m.prepare(joined, name, checks[name]); r.err != nil {
				return
			}
			if _, err := os.Stat(m.pass(key)); err == nil {
				r.passed = true
				return
			}
			known.Lock()
			r.mainFails = broken[key]
			known.Unlock()
			if r.mainFails != "" {
				return
			}
			began := time.Now()
			r.passed, r.err = m.runCheck(name, key, checks[name], r.output)
			r.seconds = time.Since(began).Seconds()
			d, has := onMain.Fast[name]
			if r.err != nil || r.passed || !has {
				return
			}
			// Is it the change, or main itself? An earlier pass does not answer that.
			if key, r.err = m.prepare(main, name, d); r.err != nil {
				return
			}
			known.Lock()
			r.mainFails = broken[key]
			known.Unlock()
			if r.mainFails == "" {
				file := filepath.Join(output, name+".main.log")
				var passed bool
				if passed, r.err = m.runCheck(name, key, d, file); r.err == nil && !passed {
					r.mainFails = file
					known.Lock()
					broken[key] = file
					known.Unlock()
				}
			}
		}()
	}
	all.Wait()
	var own, mains []work.FailedCheck
	var reasons []string
	for _, r := range results {
		err = errors.Join(err, r.err)
		if r.seconds > 0 {
			seconds[r.name] = r.seconds
		}
		if r.err != nil || r.passed {
			continue
		}
		if r.mainFails != "" {
			mains = append(mains, work.FailedCheck{Check: r.name, Output: r.mainFails, Last: tail(r.mainFails)})
			reasons = append(reasons, fmt.Sprintf("Main at %s does not pass %s.", main, r.name))
		} else {
			own = append(own, work.FailedCheck{Check: r.name, Output: r.output, Last: tail(r.output)})
		}
	}
	switch {
	case err != nil:
		return none, err
	case len(own) > 0:
		return work.MergeAnswer{Outcome: work.NotMerged, Failed: own, Seconds: seconds}, nil
	case len(mains) > 0:
		return work.MergeAnswer{Outcome: work.StillWaits, Reason: strings.Join(reasons, " "), Failed: mains, Seconds: seconds}, nil
	}
	return none, nil
}

func (m Merger) pass(key string) string { return filepath.Join(m.Dir, "passes", key) }

// place is the kept folder of a check. files has what the check names and
// nothing else, so that a file somebody forgot to name is missing at once.
func (m Merger) place(name string) string { return filepath.Join(m.Dir, "checks", name) }

// prepare makes the folder, and returns the name of a pass: the files, the
// command and the inputs.
func (m Merger) prepare(commit, name string, d definition) (string, error) {
	place := m.place(name)
	files, inputs := filepath.Join(place, "files"), filepath.Join(place, "inputs")
	if err := errors.Join(os.MkdirAll(files, 0700), os.RemoveAll(inputs)); err != nil {
		return "", err
	}
	if err := os.Mkdir(inputs, 0700); err != nil {
		return "", err
	}
	git := func(index, stdin string, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Stdin = files, strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_DIR="+m.Authority, "GIT_WORK_TREE="+files, "GIT_INDEX_FILE="+filepath.Join(place, index))
		return run(cmd)
	}
	chosen, err := git("chosen", "", append([]string{"ls-tree", "-r", "-z", "--full-tree", commit, "--"}, d.Uses...)...)
	if err == nil {
		_, err = git("chosen", "", "read-tree", "--empty")
	}
	if err == nil {
		_, err = git("chosen", chosen, "update-index", "-z", "--index-info")
	}
	if err != nil {
		return "", err
	}
	tree, err := git("chosen", "", "write-tree")
	// The other index knows what is in the folder, so only what differs is
	// written. The last two undo what an earlier check changed there.
	for _, args := range [][]string{{"read-tree", "--reset", "-u", tree}, {"checkout-index", "-q", "-f", "-a"}, {"clean", "-q", "-ffdx"}} {
		if err == nil {
			_, err = git("index", "", args...)
		}
	}
	if err != nil {
		return "", err
	}
	id := sha256.New()
	fmt.Fprintf(id, "%s\n%q\n", tree, d.Run)
	for _, input := range d.Inputs {
		f, err := os.Open(filepath.Join(m.Inputs, input))
		if err != nil {
			return "", err
		}
		sum := sha256.New()
		_, err = io.Copy(sum, f)
		f.Close()
		if err != nil {
			return "", err
		}
		fmt.Fprintf(id, "%q %x\n", input, sum.Sum(nil))
		if err = os.Symlink(f.Name(), filepath.Join(inputs, input)); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", id.Sum(nil)), nil
}

// runCheck runs the command in the prepared folder, with an empty home and
// without a download, and notes a pass.
func (m Merger) runCheck(name, key string, d definition, output string) (bool, error) {
	modules := filepath.Join(m.Dir, "modules")
	if err := errors.Join(os.MkdirAll(modules, 0700), os.MkdirAll(filepath.Dir(m.pass(key)), 0700)); err != nil {
		return false, err
	}
	if _, err := run(exec.Command("tar", "-xzf", m.Modules, "-C", modules)); err != nil {
		return false, err
	}
	home, err := os.MkdirTemp("", "gui2-check-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(home)
	env := []string{"HOME=" + home, "PATH=" + m.Path, "TZ=" + os.Getenv("TZ"), "OFFLOAD_INPUTS=" + filepath.Join(m.place(name), "inputs"),
		"GOCACHE=" + GoCache(filepath.Dir(m.Dir)), "GOMODCACHE=" + filepath.Join(m.Dir, "gomodules"),
		"GOPROXY=file://" + filepath.Join(modules, "modules"), "GOSUMDB=off", "GOTOOLCHAIN=local"}
	status, err := execute(d.Run, filepath.Join(m.place(name), "files"), env, output, limit)
	if err != nil || status != 0 {
		return false, err
	}
	return true, os.WriteFile(m.pass(key), nil, 0600)
}

// execute runs a command in dir to its end, and ends what it leaves running.
// The status is -1 if it was killed, also for taking longer than the limit.
func execute(command, dir string, env []string, output string, limit time.Duration) (status int, err error) {
	log, err := os.Create(output)
	if err != nil {
		return 0, err
	}
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what it left running
	if ctx.Err() != nil {
		_, err = fmt.Fprintf(log, "\nIt did not end within %.0f minutes.\n", limit.Minutes())
		return -1, err
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// tail is the end of an output. What cannot be read is still named by its path.
func tail(file string) string {
	data, _ := os.ReadFile(file)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(lines[max(0, len(lines)-30):], "\n")
}
