// Package merging puts submitted commits on main, one after the other, each
// checked together with main as it is then.
package merging

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Merger works in Dir, beside the project's records. Authority is the
// repository that holds main. Inputs is the folder with what the checks need
// from outside: Modules is an archive of Go modules in it, and SDK the Go for
// Linux, of the version that is installed here. A project that does not use Go
// has neither. Workers are places of the pool, the same ones for all projects
// of this user, and Pool is the folder where they are kept.
type Merger struct {
	Workspace, Dir, Authority, Inputs, Modules, SDK, Path, Pool string

	Workers []string

	// MainFails, if set, hears of each check that main itself does not pass, at
	// every try of a change that waits for that.
	MainFails func(commit, check, output string) error
	// LongFails hears why a round of long tests cannot run, at each try. Long needs it.
	LongFails func(version string, reason error) error

	// Replaced, if set, is asked between two changes. Once it says yes, HandOver
	// has another process do the rest of the line.
	Replaced func() bool
	HandOver func() error
}

// New gets the workers that the project's own settings name. They count only as
// long as no project has named any.
func New(p project.Project, authority, modules, sdk, path string, workers []string) (Merger, error) {
	dir, err := p.Operations()
	if err != nil {
		return Merger{}, err
	}
	inputs := filepath.Join(dir, "inputs")
	if modules != "" {
		inputs = filepath.Dir(modules)
	}
	pool := filepath.Join(dir, "..", "..", "workers") // beside the folder with the records of all projects
	workers, err = shared(pool, workers)
	return Merger{Workspace: p.Workspace, Dir: filepath.Join(dir, "merging"), Authority: authority, Inputs: inputs, Modules: modules, SDK: sdk, Path: path, Pool: pool, Workers: workers}, err
}

// GoCache is the one cache of compiled code of a project, for its checks and
// its worktrees. dir holds the project's records.
func GoCache(dir string) string { return filepath.Join(dir, "merging", "gocache") }

// GoEnv makes a Go command in any folder of the project use that cache. Without
// the flag the path of the folder is in the compiled code, so each folder would
// compile and keep everything once more. What a killed command leaves lies in a
// folder of the project too, where worker.sh can clear it.
func GoEnv(dir string) []string {
	tmp := filepath.Join(dir, "merging", "gotmp")
	_ = os.MkdirAll(tmp, 0700) // Go does not make it, and says so itself if it is missing.
	return []string{"GOCACHE=" + GoCache(dir), "GOTMPDIR=" + tmp, "GOFLAGS=-trimpath"}
}

// Submit puts the commit in line, has start look at the line, and waits until
// something is known. It can be repeated after any interruption.
func Submit(s *work.Store, m work.Merge, start func() error) (work.MergeAnswer, error) {
	for {
		row, err := s.Submit(m)
		if err == nil && row.Answer == nil {
			err = start()
		}
		for err == nil && row.Answer == nil {
			time.Sleep(100 * time.Millisecond)
			row, err = s.Merge(row.ID)
		}
		if err != nil {
			return work.MergeAnswer{}, err
		}
		a := *row.Answer
		if a.Commit == m.Revision {
			return a, nil
		}
		if a.Outcome == work.Merged {
			a.Reason = a.Commit + " was being merged already."
			return a, nil
		}
	}
}

// Waiting asks whether the line needs a look, and that everything in it gets
// one. A process that is merging sees to the line itself.
func Waiting(s *work.Store, dir string) (bool, error) {
	due, err := s.MergeDue()
	if err != nil || !due {
		return false, err
	}
	lock, err := project.Lock(filepath.Join(dir, "merging.lock"))
	if err != nil || lock == nil {
		return true, err
	}
	defer lock.Close()
	return true, s.RetryMerges()
}

// Run merges what is in line and ends when nothing is left that it has not
// looked at. Killed at any moment, it can be started again.
func (m Merger) Run(s *work.Store) error {
	for {
		lock, err := project.Lock(filepath.Join(filepath.Dir(m.Dir), "merging.lock"))
		if err != nil || lock == nil {
			return err // Whoever holds it looks at the line once more afterwards.
		}
		err = m.line(s)
		lock.Close()
		if err != nil {
			return err
		}
		if next, err := s.NextMerge(); err != nil || next == nil {
			return err
		}
		if m.replaced() {
			return m.HandOver()
		}
	}
}

func (m Merger) replaced() bool { return m.Replaced != nil && m.Replaced() }

func (m Merger) line(s *work.Store) (problem error) {
	broken := map[string]string{}
	for {
		next, err := s.NextMerge()
		if err != nil || next == nil || m.replaced() {
			return errors.Join(problem, err)
		}
		answer, err := m.try(s, *next, broken)
		if errors.Is(err, work.ErrReplaced) {
			continue
		}
		if err != nil { // Of ours or of the machine, not of the change.
			problem = errors.Join(problem, err)
			answer = waits(fmt.Sprintf("The merge could not be done, and is tried again every minute: %v", err))
		}
		if answer.Outcome == work.Merged {
			m.follow()
			err = s.RetryMerges() // It may be what the others waited for.
		} else {
			answer.Commit = next.Revision
			err = s.EndTry(*next, answer)
		}
		if err != nil && !errors.Is(err, work.ErrReplaced) {
			return errors.Join(problem, err)
		}
	}
}

// follow moves main in the project's folder to the newest one, with the files if
// main is checked out there. Git refuses where that would touch what somebody
// changed, or commits of the folder's own; a later merge tries again. The merge
// is recorded by now, so a failure only goes to the log.
func (m Merger) follow() {
	folder := func(args ...string) (string, error) {
		cmd := m.command("git", args...)
		cmd.Dir = m.Workspace
		return run(cmd)
	}
	main, err := m.Base()
	if on, _ := folder("symbolic-ref", "-q", "HEAD"); err == nil && on == "refs/heads/main" {
		// By itself Git overwrites ignored files, and may be set to stash.
		_, err = folder("merge", "-q", "--ff-only", "--no-autostash", "--no-overwrite-ignore", main)
	} else if err == nil {
		_, err = folder("fetch", "-q", "--no-tags", "--no-write-fetch-head", m.Authority, "refs/heads/main:refs/heads/main")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), "the project's folder stays behind main:", err)
	}
}

func waits(reason string) work.MergeAnswer {
	return work.MergeAnswer{Outcome: work.StillWaits, Reason: reason}
}

func refused(reason string) work.MergeAnswer {
	return work.MergeAnswer{Outcome: work.NotMerged, Reason: reason}
}

// asked turns a refusal of Work into the answer. Any other error stays one.
func asked(err error) (work.MergeAnswer, error) {
	switch {
	case errors.Is(err, work.ErrPaused):
		return waits("The project is paused."), nil
	case errors.Is(err, work.ErrHalted):
		return waits(err.Error()), nil
	case errors.Is(err, work.ErrAttempt), work.Refused(err):
		return refused(err.Error()), nil
	}
	return work.MergeAnswer{}, err
}

// try takes the steps of one merge. Before main has moved nothing has happened.
// After that the first step finds the commit on main, and only records it.
func (m Merger) try(s *work.Store, c work.Merge, broken map[string]string) (work.MergeAnswer, error) {
	var none work.MergeAnswer
	if err := m.guard(); err != nil {
		return none, err
	}
	if _, err := m.git("fetch", "-q", "--no-tags", "--no-write-fetch-head", m.Workspace, c.Revision); err != nil {
		return none, err
	}
	output := m.output(c.ID)
	if err := os.MkdirAll(output, 0700); err != nil {
		return none, err
	}
	seconds := map[string]float64{}
	for {
		main, err := m.git("rev-parse", "--verify", "refs/heads/main")
		if err != nil {
			return none, err
		}
		there, err := m.holds("merge-base", "--is-ancestor", c.Revision, main)
		if err != nil {
			return none, err
		}
		if there {
			// If it came with another change, the ticket still has to allow it.
			if c.Joined == "" {
				if err = s.MayMerge(c); err != nil {
					return asked(err)
				}
			}
			return m.record(s, c, main, output, seconds)
		}
		tree, conflicts, err := m.join(main, c.Revision)
		if err != nil {
			return none, err
		}
		if conflicts != nil {
			return work.MergeAnswer{Outcome: work.NotMerged, Main: main, Conflicts: conflicts}, m.fetch(main)
		}
		what := c.Ticket
		if what == "" {
			what = c.Revision
		}
		joined, err := m.git("-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost", "commit-tree", tree, "-p", main, "-p", c.Revision, "-m", "Merge "+what)
		if err != nil {
			return none, err
		}
		if err = s.NoteJoined(c, joined); err != nil {
			if errors.Is(err, work.ErrReplaced) {
				return none, err
			}
			return asked(err)
		}
		answer, err := m.check(joined, main, output, seconds, broken)
		if err == nil && answer.Outcome == work.NotMerged {
			answer.Main = main
			err = m.fetch(main)
		}
		if err != nil || answer.Outcome != "" {
			return answer, err
		}
		if err = s.MayMerge(c); err != nil {
			return asked(err)
		}
		if err = m.unlock(); err != nil {
			return none, err
		}
		if _, err = m.git("update-ref", "refs/heads/main", joined, main); err != nil {
			if now, e := m.git("rev-parse", "--verify", "refs/heads/main"); e != nil || now == main {
				return none, errors.Join(err, e)
			}
			continue // Somebody else moved it.
		}
		c.Joined = joined
	}
}

// output is the folder with the output of the checks of a try.
func (m Merger) output(id int64) string { return filepath.Join(m.Dir, "output", fmt.Sprint(id)) }

// record finds the version of main that brought the commit.
func (m Merger) record(s *work.Store, c work.Merge, main, output string, seconds map[string]float64) (work.MergeAnswer, error) {
	a := work.MergeAnswer{Outcome: work.Merged, Commit: c.Revision, Seconds: seconds}
	mainline, err := m.git("rev-list", "--first-parent", main)
	if err != nil {
		return a, err
	}
	base := ""
	for _, version := range strings.Fields(mainline) { // the newest first
		there, err := m.holds("merge-base", "--is-ancestor", c.Revision, version)
		if err != nil {
			return a, err
		}
		if !there {
			base = version
			break
		}
		a.Main = version
	}
	return a, s.RecordMerge(c, a, base, output)
}

// join merges two commits without a worktree.
func (m Merger) join(main, revision string) (tree string, conflicts []string, err error) {
	cmd := m.command("git", "-c", "core.quotePath=false", "merge-tree", "--write-tree", "--name-only", "--no-messages", main, revision)
	out, err := cmd.Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == 1 && len(lines) > 1 {
			return "", lines[1:], nil
		}
		return "", nil, fmt.Errorf("git merge-tree: %w: %s", err, exit.Stderr)
	}
	return lines[0], nil, err
}

const hook = `#!/bin/sh
test "$1" != refs/heads/main || { echo 'main moves only with dev submit or gui2 submit' >&2; exit 1; }
`

// guard has the repository refuse every push to main. Without it, a push would
// get there unchecked in every project where nobody thought of this.
func (m Merger) guard() error {
	path := filepath.Join(m.Authority, "hooks", "update")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", []byte(hook), 0700); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// unlock removes what a git that was killed while it moved main has left. Only
// this process moves main, so a lock that is some seconds old is nobody's.
func (m Merger) unlock() error {
	for _, name := range []string{"HEAD.lock", "refs/heads/main.lock"} {
		path := filepath.Join(m.Authority, name)
		info, err := os.Stat(path)
		if err == nil && time.Since(info.ModTime()) > 2*time.Second {
			err = os.Remove(path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (m Merger) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = m.Authority
	return cmd
}

func (m Merger) git(args ...string) (string, error) { return run(m.command("git", args...)) }

// holds is for the questions that git answers with its exit status.
func (m Merger) holds(args ...string) (bool, error) {
	_, err := m.git(args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func run(cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("%s: %w: %s", strings.Join(cmd.Args, " "), err, exit.Stderr)
	}
	return strings.TrimSpace(string(out)), err
}
