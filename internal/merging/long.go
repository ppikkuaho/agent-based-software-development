package merging

import (
	"errors"
	"fmt"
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
	use       = "use"   // and the command that puts it into use has a row with this one
	noVerdict = 75      // the exit status of a test that could not judge
)

// longTest is one entry under long in pipeline.json. No version comes into use
// without a pass of the tests with Use.
type longTest struct {
	Run, Every string
	Use        bool
}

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
	use     bool // the version is good, but not in use yet
	left    bool // a test has not judged this version, also if it is not due yet
	closed  bool // all of it runs in the sandbox, and use not at all
}

// usable says whether the version is to be put into use now.
func (r round) usable(s *work.Store, version string) (bool, error) {
	if r.Use == "" {
		return false, nil
	}
	if last, err := s.LastTrial(use); err != nil || last != nil && (last.Version == version || r.closed && wasNotRun(*last)) {
		return false, err
	}
	marked := map[string]bool{}
	for name, l := range r.Long {
		marked[name] = l.Use
	}
	return s.Good(version, marked)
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
	if r.closed, err = work.Sandboxed(filepath.Dir(m.Dir)); err != nil {
		return r, err
	}
	var made *work.Trial
	if r.Build != "" {
		if made, err = s.LastTrial(build); err != nil || made != nil && made.Version == r.version && made.Outcome != work.Pass {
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
	// The marked ones first: a good version does not wait for the others.
	slices.SortStableFunc(r.due, func(a, b string) int {
		switch {
		case r.Long[a].Use == r.Long[b].Use:
			return 0
		case r.Long[a].Use:
			return -1
		}
		return 1
	})
	if len(r.due) == 0 && made != nil && made.Outcome == work.Pass {
		// A pause or a kill came between. Main can be newer than this build.
		if r.use, err = r.usable(s, made.Version); r.use {
			r.version, r.left = made.Version, true
		}
	}
	return r, err
}

// LongDue says whether gui2 long has something to do, and whether the newest
// version still waits for a judgment or its use, now or later.
func (m Merger) LongDue(s *work.Store) (due, left bool, err error) {
	r, err := m.round(s)
	return len(r.due) > 0 || r.use, r.left, err
}

// Long runs the due tests on the newest main, one after the other, and puts the
// version into use as soon as it is good. A run has a row at its end, so after
// a kill it is simply still due.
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
	if r, err = m.round(s); err != nil || len(r.due) == 0 && !r.use {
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
	objects := "--shared"
	if r.closed { // The repository of main is closed there, and a link to one of its files would open that.
		objects = "--no-hardlinks"
	}
	if _, err = m.git("clone", "-q", objects, "--no-checkout", m.Authority, checkout); err != nil {
		return err
	}
	if _, err = m.git("-C", checkout, "checkout", "-q", "--detach", r.version); err != nil {
		return err
	}
	own := []string{"GUI2_INPUTS=" + m.Inputs}
	kept := filepath.Join(dir, "builds", r.version) // what the next build removes
	place := kept
	if r.closed { // The build may write only in a folder that is there, and its own must not be there yet.
		kept += ".closed"
		place = filepath.Join(kept, "build")
	}
	if r.Build != "" {
		own = append(own, "GUI2_BUILD="+place)
	}
	try := func(test, command string) (outcome string, err error) {
		t := work.Trial{Test: test, Version: r.version, Began: time.Now().Format(time.RFC3339Nano), Outcome: work.Fail, Folder: output}
		log, err := os.Create(Output(t))
		if err != nil {
			return "", err
		}
		defer log.Close()
		words := []string{"-n", "10"} // Second to whatever else runs here.
		if r.closed {
			read, write := []string{m.Inputs}, []string{checkout}
			if test == build {
				write = append(write, kept)
			} else if r.Build != "" {
				read = append(read, place)
			}
			var in *Inside
			if in, err = m.Enter(forChecks, filepath.Dir(checkout), false, read, write, own...); err != nil {
				return "", err
			}
			defer func() { err = errors.Join(err, in.Leave()) }()
			words = append(words, in.Words...)
		}
		cmd := exec.Command("nice", append(words, "sh", "-c", command)...)
		cmd.Dir, cmd.Env = checkout, slices.Concat(os.Environ(), GoEnv(dir), []string{"PATH=" + m.Path}, own)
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
		made, err := s.LastTrial(build)
		if err != nil {
			return err
		}
		_, gone := os.Stat(place)
		// Otherwise it has passed, or no test would be due. It can lie in the other place, from before the list changed.
		if made == nil || made.Version != r.version || gone != nil {
			if err = errors.Join(os.RemoveAll(kept), os.MkdirAll(filepath.Dir(place), 0700)); err != nil {
				return err
			}
			if outcome, err := try(build, r.Build); err != nil || outcome != work.Pass {
				return err
			}
			keep := []string{filepath.Base(kept)}
			if last, err := s.LastTrial(use); err != nil {
				return err
			} else if last != nil && wasNotRun(*last) { // The command that was told needs its build.
				keep = append(keep, last.Version+".closed")
			}
			if err = clear(filepath.Dir(kept), keep...); err != nil {
				return err
			}
		}
	}
	for {
		if paused, err := s.Paused(); paused || err != nil {
			return err
		}
		good, err := r.usable(s, r.version)
		switch {
		case err != nil:
		case good && r.closed:
			err = m.notRun(s, r, output, own)
		case good:
			_, err = try(use, r.Use)
		case len(r.due) == 0:
			return nil
		default:
			_, err = try(r.due[0], r.Long[r.due[0]].Run)
			r.due = r.due[1:]
		}
		if err != nil {
			return err
		}
	}
}

// clear removes every other build, unless a process has its folder in its
// command: that one runs from it, or was given it.
func clear(builds string, keep ...string) error {
	running, err := run(exec.Command("ps", "-axwwo", "command="))
	if err != nil {
		return err
	}
	old, err := os.ReadDir(builds)
	for _, b := range old {
		if place := filepath.Join(builds, b.Name()); !slices.Contains(keep, b.Name()) && !strings.Contains(running, place) {
			err = errors.Join(err, os.RemoveAll(place))
		}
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
