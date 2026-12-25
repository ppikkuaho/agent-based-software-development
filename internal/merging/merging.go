// Package merging puts submitted commits on main, all that wait at once, checked
// together with main as it is then.
package merging

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gui2/internal/development"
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

	Runs string // where RunCommand makes its folder; if empty, among the temporary files

	// MainFails, if set, hears of each check that main itself does not pass, at
	// every try of a change that waits for that.
	MainFails func(commit, check, output string) error
	// LongFails hears why a round of long tests cannot run, at each try. Long needs it.
	LongFails func(version string, reason error) error

	// FromClosed says that the files come from a closed folder. Then they run in the
	// sandbox, whatever the project's list says by now.
	FromClosed bool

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
		var next []work.Merge
		if err == nil {
			next, err = s.InLine()
		}
		if err != nil || next == nil {
			m.clear() // Without the lock, so that no merge waits for it.
			return err
		}
		if m.replaced() {
			return m.HandOver()
		}
	}
}

func (m Merger) replaced() bool { return m.Replaced != nil && m.Replaced() }

// line is one look at everything in line.
type line struct {
	Merger
	s       *work.Store
	broken  map[string]string // see check
	problem error             // of ours or of the machine; whoever submitted is told, too
}

func (m Merger) line(s *work.Store) error {
	l := &line{m, s, map[string]string{}, nil}
	for {
		waiting, err := s.InLine()
		if err != nil || waiting == nil || m.replaced() {
			return errors.Join(l.problem, err)
		}
		if err = l.round(waiting); err != nil {
			return errors.Join(l.problem, err)
		}
	}
}

// round merges the first change in line and all that join cleanly on top of it,
// or finds out why the first cannot be merged. If they do not pass together, the
// first half goes alone. Once that is on main the fault must be in the rest, which
// goes on in halves until one change is refused or none is left. This only says
// what is tried next. All others are in line for the next round.
func (l *line) round(waiting []work.Merge) error {
	group, err := l.record(waiting, work.MergeAnswer{})
	var rest []work.Merge // the other half of the last group that failed together
	for err == nil && len(group) > 0 {
		var a work.MergeAnswer
		group, a, err = l.try(group)
		if err == nil && a.Outcome == "" {
			if len(group) == 0 && !l.replaced() {
				group, rest = halves(rest)
			}
			group, err = l.record(group, work.MergeAnswer{}) // One can have come to main with another.
			continue
		}
		if len(group) == 0 {
			continue
		}
		if len(group) == 1 {
			return l.end(group[0], a, err)
		}
		group, rest = halves(group) // One change can be the reason for an error, too.
		group, err = l.record(group, work.MergeAnswer{})
	}
	return err
}

func halves(group []work.Merge) (first, rest []work.Merge) {
	n := min(len(group), max(1, len(group)/2))
	return group[:n], group[n:]
}

// end records why a change is not merged.
func (l *line) end(c work.Merge, a work.MergeAnswer, err error) error {
	if err != nil && !errors.Is(err, work.ErrReplaced) { // Of ours or of the machine, not of the change.
		l.problem = errors.Join(l.problem, err)
		began := a.Began
		a, err = waits(fmt.Sprintf("The merge could not be done, and is tried again every minute: %v", err)), nil
		a.Began = began
	}
	if err == nil {
		a.Commit = c.Revision
		err = l.s.EndTry(c, a)
	}
	if errors.Is(err, work.ErrReplaced) {
		return nil
	}
	return err
}

// ask gives the changes that Work allows, and answers the others, whose try began then.
func (l *line) ask(group []work.Merge, began time.Time, may func(work.Merge) error) (allowed []work.Merge, err error) {
	for _, c := range group {
		if err = may(c); err == nil {
			allowed = append(allowed, c)
			continue
		}
		a, err := asked(err)
		a.Began = began
		if err = l.end(c, a, err); err != nil {
			return nil, err
		}
	}
	return allowed, nil
}

// follow moves main in the project's folder to the newest one, with the files if
// main is checked out there. Git refuses where that would touch what somebody
// changed, or commits of the folder's own; a later merge tries again. The merge
// is recorded by now, so a failure only goes to the log.
func (m Merger) follow() {
	folder := func(args ...string) (string, error) {
		cmd := m.command(args...)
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
// After that record finds the changes on main. Without an answer or an error,
// those that it gives back are to be tried again.
func (l *line) try(group []work.Merge) ([]work.Merge, work.MergeAnswer, error) {
	none := work.MergeAnswer{Began: time.Now()} // the same for the whole group
	main, err := l.git("rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return group, none, err
	}
	clean, joined, conflicts, err := l.stack(main, group)
	if err != nil {
		return group[:1], none, err
	}
	if conflicts != nil {
		return group[:1], work.MergeAnswer{Outcome: work.NotMerged, Main: main, Conflicts: conflicts, Began: none.Began}, l.fetch(main)
	}
	group = clean
	allowed, err := l.ask(group, none.Began, func(c work.Merge) error { return l.s.NoteJoined(c, joined) })
	if err != nil || len(allowed) < len(group) {
		return allowed, none, err
	}
	output, seconds := l.output(group[len(group)-1].ID), map[string]float64{}
	if err = os.MkdirAll(output, 0700); err != nil {
		return group, none, err
	}
	m := l.Merger
	if m.FromClosed, err = l.fromClosed(group); err != nil {
		return group, none, err
	}
	answer, err := m.check(joined, main, output, seconds, l.broken, len(group) == 1)
	answer.Began = none.Began
	if err == nil && answer.Outcome == work.NotMerged {
		answer.Main = main
		err = l.fetch(main)
	}
	if err != nil || answer.Outcome != "" {
		return group, answer, err
	}
	allowed, err = l.ask(group, none.Began, l.s.MayMerge)
	if err != nil || len(allowed) < len(group) {
		return allowed, none, err
	}
	if err = l.unlock(); err != nil {
		return group, none, err
	}
	if _, err = l.git("update-ref", "refs/heads/main", joined, main); err != nil {
		if now, e := l.git("rev-parse", "--verify", "refs/heads/main"); e != nil || now == main {
			return group, none, errors.Join(err, e)
		}
		return group, none, nil // Somebody else moved it.
	}
	for i := range group {
		group[i].Joined = joined
	}
	_, err = l.record(group, work.MergeAnswer{Began: none.Began, Seconds: seconds})
	return nil, none, err
}

// fromClosed says whether any of the changes was made in a closed folder.
func (l *line) fromClosed(group []work.Merge) (bool, error) {
	for _, c := range group {
		if c.Ticket == "" {
			continue
		}
		root, err := l.s.Root(c.Attempt)
		if err != nil {
			return false, err
		}
		if closed, err := development.OpenClosed(project.Project{}, root); closed != nil || err != nil {
			return closed != nil, err
		}
	}
	return false, nil
}

// unchecked marks a version of main that was checked only together with the
// ones after it. No record names it.
const unchecked = "Checked only together with the merges after it."

// stack joins the changes with main, one merge commit after the other. Only the
// first is told of a conflict or an error; a later one is left out.
func (m Merger) stack(main string, waiting []work.Merge) (group []work.Merge, joined string, conflicts []string, err error) {
	merge := func(tree, onto string, c work.Merge, more ...string) (string, error) {
		what := cmp.Or(c.Ticket, c.Revision)
		return m.git(append([]string{"-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost", "commit-tree", tree, "-p", onto, "-p", c.Revision, "-m", "Merge " + what}, more...)...)
	}
	joined = main
	for _, c := range waiting {
		tree, conflicts, err := m.join(joined, c.Revision)
		next := ""
		if err == nil && conflicts == nil {
			next, err = merge(tree, joined, c, "-m", unchecked)
		}
		if next != "" {
			group, joined = append(group, c), next
		} else if group == nil {
			return nil, "", conflicts, err
		}
	}
	joined, err = merge(joined+"^{tree}", joined+"^1", group[len(group)-1])
	return group, joined, nil, err
}

// output is the folder with the output of the checks of a try. Changes that are
// checked together have that of the last one.
func (m Merger) output(id int64) string { return filepath.Join(m.Dir, "output", fmt.Sprint(id)) }

// record records the changes that are on main, and gives the others. try is what
// is known of the try that brought them, if one did; the last one gets its seconds.
func (l *line) record(group []work.Merge, try work.MergeAnswer) (others []work.Merge, err error) {
	merged := false
	for i, c := range group {
		a := try
		if i < len(group)-1 {
			a.Seconds = nil
		}
		a, err := l.recordOne(c, a)
		if err == nil && a.Outcome == "" {
			others = append(others, c)
		} else if err == nil && a.Outcome == work.Merged {
			merged = true
		} else if err = l.end(c, a, err); err != nil {
			return nil, err
		}
	}
	if merged {
		l.follow()
		err = l.s.RetryMerges() // It may be what the others waited for.
	}
	return others, err
}

// recordOne finds the version of main that brought the commit. Without an
// outcome none has.
func (l *line) recordOne(c work.Merge, a work.MergeAnswer) (work.MergeAnswer, error) {
	err := l.guard()
	if err == nil && c.Joined == "" { // Otherwise it is here already.
		_, err = l.git("fetch", "-q", "--no-tags", "--no-write-fetch-head", l.Workspace, c.Revision)
	}
	if err != nil {
		return a, err
	}
	mainline, err := l.mainline()
	if err != nil {
		return a, err
	}
	base := ""
	for _, version := range mainline { // the newest first
		there, err := l.holds("merge-base", "--is-ancestor", c.Revision, version)
		if err != nil {
			return a, err
		}
		if !there {
			base = version
			break
		}
		a.Main = version
	}
	if a.Main == "" {
		return a, nil
	}
	// If it came with another change, the ticket still has to allow it.
	if c.Joined != a.Main {
		if err = l.s.MayMerge(c); err != nil {
			return asked(err)
		}
	}
	id, err := l.s.MergedAs(a.Main)
	if err != nil {
		return a, err
	}
	a.Outcome, a.Commit = work.Merged, c.Revision
	return a, l.s.RecordMerge(c, a, base, l.output(cmp.Or(id, c.ID)))
}

// join merges two commits without a worktree.
func (m Merger) join(main, revision string) (tree string, conflicts []string, err error) {
	cmd := m.command("-c", "core.quotePath=false", "merge-tree", "--write-tree", "--name-only", "--no-messages", main, revision)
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

func (m Merger) command(args ...string) *exec.Cmd {
	cmd := project.Git(args...)
	cmd.Dir = m.Authority
	return cmd
}

func (m Merger) git(args ...string) (string, error) { return run(m.command(args...)) }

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
