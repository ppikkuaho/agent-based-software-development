// Package line decides whose turn it is and what the result of a check means. It
// has the records of the merge queue and the limit of time.
package line

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"core/housekeeping"
	"core/machines"
	"core/mergequeue/internal/repository"
	"core/number"
	"core/storage"
)

// Report is how a change stands. Good: it is on main, and Main is that commit.
// Files are then those that it touched. Bad: Files are in conflict, or a check
// failed with Output. Project is the one it was handed in for, however it stands.
type Report struct {
	number.State
	Project string
	Main    string
	Files   []string
	Output  string
}

// change is all that is recorded of one. It has at most one run that is open:
// Run, or OnMain once Run counts as red. Between two tries it has neither Run nor
// Ready, and Joined and Touched are of the last one.
type change struct {
	N               number.N
	Project, Commit string
	State           number.State // Why belongs to the latest result
	Files           []string     // in conflict
	Main, Joined    string       // joined with this main, to this commit; once good, Main is the one that has it
	Touched         []string     // by Joined
	Ready           bool         // Joined needs no check
	Command         string       // of the check that runs, to be read
	Limit           int          // seconds, of the same
	Run, OnMain     number.N     // the check of Joined; the same on Main alone
	Again           time.Time    // not before
}

// tried says whether the change is joined and has its check, or needs none.
func (c change) tried() bool { return c.Run != 0 || c.Ready }

var changes = storage.Of[change]("mergequeue", "change")

// later is when a change is tried again that waits for no fault of its own and
// of which nobody tells us that main has moved.
const later = 10 * time.Minute

// Line is the door of the merge queue; what it does is described there.
type Line struct {
	store    *storage.Store
	machines machines.Door
	house    housekeeping.Door
	changed  func(a *storage.Act, n number.N)
	folder   func(project string) string // the person's own, or ""
	news     chan struct{}               // has room for one, so nobody waits to wake the loop
}

func New(s *storage.Store, m machines.Door, h housekeeping.Door, changed func(a *storage.Act, n number.N),
	folder func(project string) string) *Line {
	return &Line{s, m, h, changed, folder, make(chan struct{}, 1)}
}

func (l *Line) HandIn(a *storage.Act, project, commit string) number.N {
	for _, c := range changes.All(a) {
		if c.State.Is == number.Open && c.Project == project && c.Commit == commit {
			return c.N
		}
	}
	c := change{N: a.Number(), Project: project, Commit: commit}
	changes.Put(a, c.N, c)
	a.After(l.wake)
	return c.N
}

func (l *Line) Look(a *storage.Act, n number.N) (Report, bool) {
	c, ok := changes.Get(a, n)
	r := Report{State: c.State, Project: c.Project, Files: c.Files}
	if c.State.Is == number.Good { // Until then c.Main is only what it was joined with.
		r.Main, r.Files = c.Main, c.Touched
	}
	if c.State.Is == number.Bad && c.Run != 0 {
		run, _ := l.machines.Look(a, c.Run)
		r.Output = run.Output
	}
	return r, ok
}

// Main goes by the change that began to wait last, because main can have moved
// since the others did. One that is being tried does not count: its Why can be
// the output of its own check. Nor does one without Again: main has moved since.
func (l *Line) Main(a *storage.Act, project string) number.State {
	var last change
	for _, c := range changes.All(a) {
		if c.State.Is == number.Open && c.Project == project && !c.tried() && c.Again.After(last.Again) {
			last = c
		}
	}
	if last.Again.IsZero() {
		return number.State{Is: number.Good}
	}
	return number.State{Is: number.Bad, Why: last.State.Why}
}

// Changed only wakes the loop, whatever has news: what the news means for a
// change is in the records.
func (l *Line) Changed(a *storage.Act, n number.N) { a.After(l.wake) }

func (l *Line) Start(a *storage.Act) { a.After(l.loop) }

func (l *Line) wake() {
	select {
	case l.news <- struct{}{}:
	default:
	}
}

// loop takes steps as long as one leads to the next. Then it waits for news, and
// while a change is open at most a second, for the limits and for Again. At first
// the folders catch up, because the program can end between a move and follow.
func (l *Line) loop() {
	projects := map[string]bool{}
	l.record(func(a *storage.Act) {
		for _, c := range changes.All(a) {
			projects[c.Project] = true
		}
	})
	for project := range projects {
		l.follow(project)
	}
	for {
		turns, open := l.turns()
		on := false
		for _, t := range turns {
			on = l.step(t) || on
		}
		if on {
			continue
		}
		var second <-chan time.Time
		if open {
			second = time.After(time.Second)
		}
		select {
		case <-l.news:
		case <-second:
		}
	}
}

// turn is a change whose turn it is, and what its next step has to know.
type turn struct {
	change
	result number.State // of the check that runs
	paused bool
}

// turns gives for each project the change that is being tried, otherwise, of those
// whose Again has passed, the one with the earliest, and the oldest if that is
// equal. So one that has not waited yet, as a repair of main, goes before those
// that have. Open: there are changes in line, also if all of them wait.
func (l *Line) turns() (turns []turn, open bool) {
	l.record(func(a *storage.Act) {
		next := map[string]change{}
		var projects []string
		for _, c := range changes.All(a) {
			if c.State.Is != number.Open {
				continue
			}
			open = true
			first, taken := next[c.Project]
			if !c.tried() && (taken && (first.tried() || !c.Again.Before(first.Again)) || time.Now().Before(c.Again)) {
				continue
			}
			if !taken {
				projects = append(projects, c.Project)
			}
			next[c.Project] = c
		}
		for _, project := range projects {
			t := turn{change: next[project]}
			if run := max(t.Run, t.OnMain); run != 0 { // OnMain is the later one.
				report, _ := l.machines.Look(a, run)
				t.result = result(report, t.Command, t.Limit)
			} else if t.Ready {
				t.result.Is = number.Good
			}
			if t.OnMain == 0 && t.result.Is == number.Good {
				t.paused = l.house.Paused(a)
			}
			turns = append(turns, t)
		}
	})
	return turns, open
}

// result is how a check came out. One that is over its limit counts as red from
// then on; it is not waited for until it has really ended. One that printed nothing
// is told by its command and how it ended, so that a reason is never empty.
func result(r machines.Report, command string, limit int) number.State {
	switch {
	case r.Is == number.Bad && strings.TrimSpace(r.Output) == "":
		return number.State{Is: number.Bad, Why: command + ": " + r.Why}
	case r.Is == number.Bad:
		return number.State{Is: number.Bad, Why: r.Output}
	case r.Is == number.Open && r.Where != "" && time.Since(r.Since) > time.Duration(limit)*time.Second:
		return number.State{Is: number.Bad, Why: fmt.Sprintf("The check did not end within %d seconds.", limit)}
	}
	return number.State{Is: r.Is}
}

// step does what comes next for a change and records it. False: there is nothing
// to do until there is news. If the program ends before the record, the same step
// is taken again. Only the loop changes a record, so t is still what is recorded.
func (l *Line) step(t turn) bool {
	c := t.change
	switch {
	case !c.tried():
		if err := l.begin(c); err != nil {
			l.end(c, number.State{Is: number.Bad, Why: err.Error()})
		}
	case t.result.Is == number.Open:
		return false
	case c.OnMain != 0 && t.result.Is == number.Good:
		l.end(c, number.State{Is: number.Bad, Why: c.State.Why})
	case c.OnMain != 0:
		l.wait(c, t.result.Why)
	case t.result.Is == number.Bad:
		l.tryMain(c, t.result.Why)
	case c.State.Why != "": // of an earlier try, and this one is green
		c.State.Why = ""
		l.record(func(a *storage.Act) { changes.Put(a, c.N, c) })
	case t.paused:
		return false
	default:
		l.move(c)
	}
	return true
}

// begin joins the change with the newest main and has that checked, if it needs
// that. An error is what Git or project.json says against it, and nothing is
// recorded.
func (l *Line) begin(c change) error {
	git := repository.At(c.Project)
	main, err := git.Main()
	if err != nil {
		return err
	}
	c.Main = main
	has, err := git.Has(main, c.Commit)
	if err != nil {
		return err
	}
	if has {
		l.end(c, number.State{Is: number.Good})
		return nil
	}
	joined, conflicts, err := git.Join(main, c.Commit)
	if err != nil {
		return err
	}
	if conflicts != nil {
		c.Files = conflicts
		l.end(c, number.State{Is: number.Bad, Why: "Conflicts: " + strings.Join(conflicts, ", ")})
		return nil
	}
	touched, err := git.Touched(joined)
	if err != nil {
		return err
	}
	check, err := git.Check(joined, joined)
	if err != nil {
		return err
	}
	c.Joined, c.Touched, c.Ready = joined, touched, check.Run == ""
	c.Command, c.Limit = check.Checks, check.Limit
	l.record(func(a *storage.Act) {
		if !c.Ready {
			c.Run = l.run(a, c.Project, joined, check)
		}
		changes.Put(a, c.N, c)
	})
	return nil
}

// tryMain has main alone checked, after the check of the change was red for the
// reason why. It takes main's own checks, for the same files: a change could bring
// one that main cannot pass, and would then wait for ever for its own fault.
func (l *Line) tryMain(c change, why string) {
	check, err := repository.At(c.Project).Check(c.Main, c.Joined)
	if errors.As(err, new(repository.NoCheck)) || err == nil && check.Run == "" { // counts as green
		l.end(c, number.State{Is: number.Bad, Why: why})
		return
	}
	if err != nil {
		l.wait(c, err.Error())
		return
	}
	c.State.Why, c.Command, c.Limit = why, check.Checks, check.Limit
	l.record(func(a *storage.Act) {
		l.stop(a, c)
		c.OnMain = l.run(a, c.Project, c.Main, check)
		changes.Put(a, c.N, c)
	})
}

// move puts a change that is green, or needs no check, on main, if main is still
// the one that it was joined with.
func (l *Line) move(c change) {
	there, err := repository.At(c.Project).Move(c.Main, c.Joined)
	switch {
	case err != nil:
		l.wait(c, err.Error())
	case there:
		c.Main = c.Joined
		l.end(c, number.State{Is: number.Good})
	default:
		c.Run, c.Ready = 0, false
		l.record(func(a *storage.Act) {
			changes.Put(a, c.N, c)
			mainMoved(a, c.Project)
		})
		l.follow(c.Project)
	}
}

// wait lets the others go first, because the way to main is closed for no fault
// of this change. It is tried again later.
func (l *Line) wait(c change, why string) {
	l.record(func(a *storage.Act) {
		l.stop(a, c)
		c.Run, c.OnMain, c.Ready = 0, 0, false
		c.State.Why, c.Again = why, time.Now().Add(later)
		changes.Put(a, c.N, c)
		l.changed(a, c.N)
	})
}

// end takes the change out of the line.
func (l *Line) end(c change, state number.State) {
	c.State = state
	l.record(func(a *storage.Act) {
		l.stop(a, c)
		changes.Put(a, c.N, c)
		if state.Is == number.Good {
			mainMoved(a, c.Project)
		}
		l.changed(a, c.N)
	})
	if state.Is == number.Good {
		l.follow(c.Project)
	}
}

// follow brings the person's folder to the newest main, once it is recorded that
// main has moved. If that fails the next move tries again, and the change that
// moved main is good all the same. So the reason only goes to the log.
func (l *Line) follow(project string) {
	folder := l.folder(project)
	if folder == "" {
		return
	}
	if err := repository.At(project).Follow(folder); err != nil {
		log.Printf("the folder %s stays behind main: %v", folder, err)
	}
}

// mainMoved has all that wait in the project tried again at once.
func mainMoved(a *storage.Act, project string) {
	for _, c := range changes.All(a) {
		if c.State.Is == number.Open && c.Project == project && !c.Again.IsZero() {
			c.Again = time.Time{}
			changes.Put(a, c.N, c)
		}
	}
}

// run has the check run on the files of commit. The folder has the name of the
// commit, because Machines gives the same folder for the same name.
func (l *Line) run(a *storage.Act, project, commit string, check repository.Check) number.N {
	folder := l.machines.Folder(a, project, "check-"+commit, commit)
	return l.machines.Run(a, folder, check.Run, machines.OnCopy)
}

// stop ends what still runs for the change: a check that is over its limit. It
// belongs to the act that records the result, so that the reason is not lost.
func (l *Line) stop(a *storage.Act, c change) {
	for _, n := range []number.N{c.Run, c.OnMain} {
		if run, ok := l.machines.Look(a, n); ok && run.Is == number.Open {
			l.machines.Stop(a, n)
		}
	}
}

func (l *Line) record(do func(a *storage.Act)) {
	l.store.Act(func(a *storage.Act) error { do(a); return nil })
}
