package merging

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

const (
	longLimit = 2 * time.Hour
	build     = "build" // the command that makes the build is the first test, with this name
	noVerdict = 75      // the exit status of a test that could not judge
)

// longTest is one entry under long in pipeline.json.
type longTest struct{ Run, Every string }

// every is the least time from one run to the next, 0 for each merge.
func (l longTest) every() (time.Duration, error) {
	if l.Every == "merge" {
		return 0, nil
	}
	return time.ParseDuration(l.Every)
}

// round is what the long tests still have to do on the newest main.
type round struct {
	pipeline
	version string
	due     []string
	left    bool // a test has not judged this version, also if it is not due yet
}

func (m Merger) round(s *work.Store) (r round, err error) {
	if paused, err := s.Paused(); paused || err != nil {
		return r, err // The end of a pause sets off another look.
	}
	if r.version, err = m.git("rev-parse", "--verify", "refs/heads/main"); err != nil {
		return r, err
	}
	var wrong error
	if r.pipeline, wrong, err = m.checks(r.version); wrong != nil || err != nil || len(r.Long) == 0 {
		return r, err // Every change is refused until the file is right.
	}
	if r.Build != "" {
		if made, err := s.LastTrial(build); err != nil || made != nil && made.Version == r.version && made.Outcome != work.Pass {
			return r, err // There is nothing to test before the next merge.
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Long)) {
		last, err := s.LastTrial(name)
		if err != nil {
			return r, err
		}
		if last != nil && last.Version == r.version {
			continue
		}
		r.left = true
		if last != nil && last.Outcome != work.Fail {
			began, err := time.Parse(time.RFC3339Nano, last.Began)
			if err != nil {
				return r, err
			}
			every, _ := r.Long[name].every() // It was read before.
			if time.Since(began) < every {
				continue
			}
		}
		r.due = append(r.due, name)
	}
	return r, nil
}

// LongDue says whether a long test is due on the newest main, and whether one
// still has to judge it, now or later.
func (m Merger) LongDue(s *work.Store) (due, left bool, err error) {
	r, err := m.round(s)
	return len(r.due) > 0, r.left, err
}

// Long runs the due tests on the newest main, one after the other. A run has a
// row at its end, so after a kill it is simply still due.
func (m Merger) Long(s *work.Store) (err error) {
	var r round
	defer func() {
		if err != nil {
			err = errors.Join(err, m.LongFails(r.version, err))
		}
	}()
	dir := filepath.Dir(m.Dir)
	lock, err := project.Lock(filepath.Join(dir, "long.lock"))
	if err != nil || lock == nil {
		return err
	}
	defer lock.Close()
	if r, err = m.round(s); err != nil || len(r.due) == 0 {
		return err
	}
	checkout, output := filepath.Join(dir, "long", "checkout"), filepath.Join(dir, "long", r.version)
	if err = os.MkdirAll(output, 0700); err != nil {
		return err
	}
	left, err := take(filepath.Dir(checkout)) // Ends what a killed round still has at work there.
	if err != nil {
		return err
	}
	left.Close()
	_ = exec.Command("chmod", "-R", "u+rwx", checkout).Run() // A test can leave folders without write permission.
	if err = os.RemoveAll(checkout); err != nil {
		return err
	}
	if _, err = m.git("clone", "-q", "--shared", "--no-checkout", m.Authority, checkout); err != nil {
		return err
	}
	if _, err = m.git("-C", checkout, "checkout", "-q", "--detach", r.version); err != nil {
		return err
	}
	env := append(append(os.Environ(), GoEnv(dir)...), "PATH="+m.Path, "OFFLOAD_INPUTS="+m.Inputs)
	try := func(test, command string) (outcome string, err error) {
		t := work.Trial{Test: test, Version: r.version, Began: time.Now().Format(time.RFC3339Nano), Outcome: work.Fail, Folder: output}
		log, err := os.Create(Output(t))
		if err != nil {
			return "", err
		}
		defer log.Close()
		cmd := exec.Command("nice", "-n", "10", "sh", "-c", command) // Second to whatever else runs here.
		cmd.Dir, cmd.Env = checkout, env
		status, inTime, err := execute(cmd, filepath.Dir(checkout), log, longLimit)
		switch {
		case err != nil:
			return "", err
		case !inTime:
			_, err = fmt.Fprintf(log, "\nIt did not end within %.0f minutes.\n", longLimit.Minutes())
		case status == 0:
			t.Outcome = work.Pass
		case status == noVerdict:
			t.Outcome = work.Unknown
		}
		if err != nil {
			return "", err
		}
		t.Ended = time.Now().Format(time.RFC3339Nano)
		return t.Outcome, s.RecordTrial(t)
	}
	if r.Build != "" {
		builds := filepath.Join(dir, "builds")
		place := filepath.Join(builds, r.version)
		env = append(env, "GUI2_BUILD="+place)
		made, err := s.LastTrial(build)
		if err != nil {
			return err
		}
		if made == nil || made.Version != r.version { // Otherwise it has passed, or no test would be due.
			if err = errors.Join(os.RemoveAll(place), os.MkdirAll(builds, 0700)); err != nil {
				return err
			}
			if outcome, err := try(build, r.Build); err != nil || outcome != work.Pass {
				return err
			}
			if err = errors.Join(clear(builds, r.version), trim(GoCache(dir))); err != nil {
				return err
			}
		}
	}
	for _, name := range r.due {
		if paused, err := s.Paused(); paused || err != nil {
			return err
		}
		if _, err = try(name, r.Long[name].Run); err != nil {
			return err
		}
	}
	return nil
}

// clear removes every other build, unless a process has its folder in its
// command: that one runs from it, or was given it.
func clear(builds, keep string) error {
	running, err := run(exec.Command("ps", "-axwwo", "command="))
	if err != nil {
		return err
	}
	old, err := os.ReadDir(builds)
	for _, b := range old {
		if place := filepath.Join(builds, b.Name()); b.Name() != keep && !strings.Contains(running, place) {
			err = errors.Join(err, os.RemoveAll(place))
		}
	}
	return err
}

// trim removes from Go's cache what no command has used for a day. Go itself
// does so after five, and on a busy day the cache grows by gigabytes. Go sets
// the time of a file that it uses when that is more than an hour old.
func trim(cache string) error {
	return filepath.WalkDir(cache, func(path string, f fs.DirEntry, err error) error {
		if err != nil || f.IsDir() {
			return ignoreGone(err)
		}
		info, err := f.Info()
		if err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			err = os.Remove(path)
		}
		return ignoreGone(err)
	})
}

// ignoreGone is for files that another process removes meanwhile.
func ignoreGone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Output is the file with what the test said.
func Output(t work.Trial) string { return filepath.Join(t.Folder, t.Test+".log") }

// Between names the merges after one version of main up to another, the oldest
// first. The title of a merge has its ticket.
func (m Merger) Between(from, to string) ([]string, error) {
	out, err := m.git("log", "--first-parent", "--reverse", "--format=%s (%h)", from+".."+to)
	return strings.Split(out, "\n"), err
}
