package merging

import (
	"cmp"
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
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// definition is one check of pipeline.json. Without Uses it gets every file.
// On is "mac" or "linux" if it can run only there.
type definition struct {
	Run, On      string
	Uses, Inputs []string
}

// Contents says all that pipeline.json can contain. gui2 architecture --help prints it.
const Contents = `pipeline.json in the root of the repository:
  "fast"    {"NAME": {...}}: the checks before every merge, at least one
      "run"     the command; it gets an empty HOME, and from the environment only a PATH
      "uses"    files and folders that it needs, and only those are there; without it all are, but never .git
      "inputs"  names of files that are not in the repository, from the project's folder for inputs; the command finds them in $GUI2_INPUTS
      "on"      "mac" or "linux", if it can run only there
  "budget"  the seconds that a merge may take, 60 without it: if merges usually take longer, an agent is told;
            a check is ended after three times that
  "build"   the command that makes a build of main as the folder $GUI2_BUILD, which is not there yet; it runs before long tests that are due
  "long"    {"NAME": {...}}: tests on the newest main; no merge waits for them. They run on this Mac with the real HOME, a checkout,
            $GUI2_BUILD and $GUI2_INPUTS, for two hours at most. The exit status 75 says that a test could not judge
      "run"     the command
      "every"   "merge", or the least time between two runs, such as "24h" or "90m"; after a failure the next main is tested at once
      "use"     true, if a version may come into use only after this test has passed
  "use"     the command that puts the build into use; it needs "build" and a long test with "use": true, and does not run
            while the last judgment of any other long test is a failure
A fast check that has passed is not run again until a file under uses, its command, its "on" or an input changes.
A NAME has no / and does not begin with a dot; "build" and "use" cannot be names under "long".
While a model that runs in the sandbox may build in the project, all of this runs in it on this Mac: without network,
long tests with an empty HOME, and "use" not at all.`

type pipeline struct {
	Fast   map[string]definition
	Budget float64 // the seconds a merge may take
	Build  string
	Long   map[string]longTest
	Use    string // puts the build into use
	goOn   string // where a Go command can run, like On
}

func (p pipeline) budget() float64 { return cmp.Or(p.Budget, 60) }

// Budget is the seconds that main allows a merge.
func (m Merger) Budget() (float64, error) {
	p, _, err := m.checks("refs/heads/main")
	return p.budget(), err
}

// limit ends a check that hangs.
func (p pipeline) limit() time.Duration {
	return time.Duration(3 * p.budget() * float64(time.Second))
}

var errNoChecks = errors.New(`name at least one check under "fast" in pipeline.json. gui2 architecture --help lists what it can contain.`)

// checks reads what the commit itself names. A wrong is what is wrong with it.
func (m Merger) checks(commit string) (p pipeline, wrong, err error) {
	names, err := m.git("ls-tree", "--name-only", commit, "--", "pipeline.json", "go.mod")
	if err != nil {
		return p, nil, err
	}
	files := strings.Fields(names)
	if m.SDK == "" && slices.Contains(files, "go.mod") {
		p.goOn = "mac" // No worker has a Go.
	}
	if !slices.Contains(files, "pipeline.json") {
		if !slices.Contains(files, "go.mod") {
			return p, errNoChecks, nil
		}
		p.Fast = map[string]definition{"go": {Run: "go vet ./... && go test -count=1 ./...", On: p.goOn}}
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
	if p.Budget < 0 {
		return p, errors.New("pipeline.json: the budget is a number of seconds"), nil
	}
	for name, d := range p.Fast {
		if d.Run == "" || !plain(name) {
			return p, fmt.Errorf("pipeline.json: check %q needs a name without / and a command in run", name), nil
		}
		if d.On != "" && d.On != "mac" && d.On != "linux" {
			return p, fmt.Errorf("pipeline.json: check %q can be on mac or on linux, not on %q", name, d.On), nil
		}
		for _, input := range d.Inputs {
			if !plain(input) {
				return p, fmt.Errorf("pipeline.json: %q is not the name of an input", input), nil
			}
		}
	}
	marked := false
	for name, l := range p.Long {
		marked = marked || l.Use
		if l.Run == "" || !plain(name) || name == build || name == use {
			return p, fmt.Errorf("pipeline.json: long test %q needs a name without / that is not %s or %s, and a command in run", name, build, use), nil
		}
		if _, err := l.every(); err != nil {
			return p, fmt.Errorf(`pipeline.json: every of long test %q is "merge" or a time like "24h"`, name), nil
		}
	}
	if p.Use != "" && (p.Build == "" || !marked) {
		return p, errors.New(`pipeline.json: use needs a build, and a long test with "use": true that judges it`), nil
	}
	return p, nil, nil
}

// plain says that a name can be that of a file in a folder of ours.
func plain(name string) bool { return name == filepath.Base(name) && !strings.HasPrefix(name, ".") }

type outcome struct {
	name, output string // the output of main, if main has failed with the same files
	passed       bool
	mainFails    string // the output of main alone, if it does not pass either
	seconds      float64
	err          error
}

// check runs the checks of the joined commit side by side. An answer without
// an outcome means that all have passed. Only a change that is alone has main's
// own check asked, and keeps the output of what failed. broken has, by the place inside
// or outside and the name of a pass, the output of what this process has seen fail on main alone.
func (m Merger) check(joined, main, output string, seconds map[string]float64, broken map[string]string, alone bool) (work.MergeAnswer, error) {
	var none work.MergeAnswer
	checks, wrong, err := m.checks(joined)
	if err != nil {
		return none, err
	}
	if wrong != nil {
		return refused(wrong.Error()), nil
	}
	var onMain pipeline
	if alone {
		if onMain, _, err = m.checks(main); err != nil {
			return none, err
		}
	}
	names := slices.Sorted(maps.Keys(checks.Fast))
	results := make([]outcome, len(names))
	var known sync.Mutex // guards broken
	var all sync.WaitGroup
	for i, name := range names {
		all.Add(1)
		go func() {
			defer all.Done()
			r := &results[i]
			*r = outcome{name: name, output: filepath.Join(output, name+".log")}
			failsOnMain := func(j job) string {
				known.Lock()
				defer known.Unlock()
				return broken[j.closed+j.key]
			}
			j, err := m.prepare(m.place(name), joined, checks.Fast[name], checks.limit())
			if r.err = err; err != nil {
				return
			}
			if _, err = os.Stat(m.pass(j.key)); err == nil {
				r.passed = true
				return
			}
			if r.mainFails = failsOnMain(j); r.mainFails != "" {
				r.output = r.mainFails
				return
			}
			began := time.Now()
			status, place, err := m.runCheck(j, r.output, nowhere)
			if err == nil && status == late {
				// The limit is no verdict: the place can have been slow.
				status, _, err = m.runCheck(j, r.output, place)
			}
			r.seconds = time.Since(began).Seconds()
			if r.passed = status == passed; r.passed && err == nil {
				err = errors.Join(os.MkdirAll(filepath.Dir(m.pass(j.key)), 0700), os.WriteFile(m.pass(j.key), nil, 0600))
			}
			if !alone && !r.passed {
				_ = os.Remove(r.output) // The last change can pass later without another run, and has this folder.
			}
			d, has := onMain.Fast[name]
			if r.err = err; err != nil || status != failed || !has {
				return
			}
			// Is it the change, or main itself? An earlier pass does not answer that,
			// and without a verdict main counts as sound.
			own := j.key
			if j, r.err = m.prepare(m.place(name), main, d, onMain.limit()); r.err != nil {
				return
			}
			if r.mainFails = failsOnMain(j); r.mainFails == "" {
				file := filepath.Join(output, name+".main.log")
				if status, _, r.err = m.runCheck(j, file, nowhere); r.err == nil && status == failed {
					r.mainFails = file
					known.Lock()
					broken[j.closed+j.key] = file
					known.Unlock()
				}
			}
			if r.mainFails != "" && j.key == own {
				r.output = r.mainFails
			}
		}()
	}
	all.Wait()
	var own, waits []work.FailedCheck
	var reasons []string
	for _, r := range results {
		err = errors.Join(err, r.err)
		if r.seconds > 0 {
			seconds[r.name] = r.seconds
		}
		if r.err != nil || r.passed {
			continue
		}
		failed := work.FailedCheck{Check: r.name, Output: r.output, Last: tail(r.output)}
		if r.mainFails != "" {
			waits = append(waits, failed)
			reasons = append(reasons, fmt.Sprintf("Main at %s does not pass %s. Main's output: %s.", main, r.name, r.mainFails))
			if m.MainFails != nil {
				err = errors.Join(err, m.MainFails(main, r.name, r.mainFails))
			}
		} else {
			own = append(own, failed)
		}
	}
	switch {
	case err != nil:
		return none, err
	case len(own) > 0:
		return work.MergeAnswer{Outcome: work.NotMerged, Failed: own, Seconds: seconds}, nil
	case len(waits) > 0:
		return work.MergeAnswer{Outcome: work.StillWaits, Reason: strings.Join(reasons, " "), Failed: waits, Seconds: seconds}, nil
	}
	return none, nil
}

func (m Merger) pass(key string) string { return filepath.Join(m.Dir, "passes", key) }

// place is the kept folder of a check. Its files are what the check names
// and nothing else, so that a file somebody forgot to name is missing at once.
func (m Merger) place(name string) string { return filepath.Join(m.Dir, "checks", name) }

// job is a check that is ready to run: its files, its home, the folder of its
// inputs with their digests, and the name of a pass.
type job struct {
	definition
	files, home, inputs, key string
	sums                     []string
	limit                    time.Duration
	limited                  bool   // a dev run, which needs a lock to run on this Mac
	closed                   string // the folder for Go if it runs in the sandbox, see Closed
}

// prepare makes the folder, and the name of a pass from the files, the command,
// where it can run and the inputs.
func (m Merger) prepare(place, commit string, d definition, limit time.Duration) (job, error) {
	j := job{definition: d, files: filepath.Join(place, "sent", "files"), home: filepath.Join(place, "home"), inputs: filepath.Join(place, "inputs"), limit: limit}
	if err := os.MkdirAll(j.files, 0700); err != nil {
		return j, err
	}
	running, err := take(place)
	if err != nil {
		return j, err
	}
	running.Close()
	if closed, err := work.Sandboxed(filepath.Dir(m.Dir)); err != nil {
		return j, err
	} else if closed || m.FromClosed {
		j.closed = forChecks
	}
	if err = errors.Join(os.RemoveAll(j.inputs), os.Mkdir(j.inputs, 0700)); err != nil {
		return j, err
	}
	// Git cannot take away what lies in a folder that an earlier check closed.
	if _, err = run(exec.Command("find", j.files, "-type", "d", "!", "-perm", "-700", "-exec", "chmod", "u+rwx", "{}", ";")); err != nil {
		return j, err
	}
	git := func(index, stdin string, args ...string) (string, error) {
		return m.files(j.files, filepath.Join(place, index), stdin, args...)
	}
	chosen, err := git("chosen", "", append([]string{"ls-tree", "-r", "-z", "--full-tree", commit, "--"}, d.Uses...)...)
	if err == nil {
		_, err = git("chosen", "", "read-tree", "--empty")
	}
	if err == nil {
		_, err = git("chosen", chosen, "update-index", "-z", "--index-info")
	}
	if err != nil {
		return j, err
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
		return j, err
	}
	id := sha256.New()
	fmt.Fprintf(id, "%s\n%q %s\n", tree, d.Run, d.On)
	for _, input := range d.Inputs {
		path := filepath.Join(m.Inputs, input)
		sum, err := digest(path)
		if err == nil {
			err = os.Symlink(path, filepath.Join(j.inputs, input))
		}
		if err != nil {
			return j, err
		}
		fmt.Fprintf(id, "%q %s\n", input, sum)
		j.sums = append(j.sums, sum)
	}
	j.key = fmt.Sprintf("%x", id.Sum(nil))
	return j, nil
}

// files runs git on a folder of files, with the objects of the authority.
func (m Merger) files(folder, index, stdin string, args ...string) (string, error) {
	cmd := project.Git(args...)
	cmd.Dir, cmd.Stdin = folder, strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), "GIT_DIR="+m.Authority, "GIT_WORK_TREE="+folder, "GIT_INDEX_FILE="+index)
	return run(cmd)
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	return fmt.Sprintf("%x", sum.Sum(nil)), err
}

// tail is the end of an output. What cannot be read is still named by its path.
func tail(file string) string {
	data, _ := os.ReadFile(file)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(lines[max(0, len(lines)-200):], "\n")
}
