// Package line decides whose turn it is and what the result of a check means. It
// has the records of the merge queue and the limit of time.
package line

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"core/housekeeping"
	"core/machines"
	"core/mergequeue/internal/repository"
	"core/number"
	"core/storage"
)

// Report is how a change stands. Good: it is on main, and Main is the commit that
// was checked and has it, the same for all that were checked together. Files are
// then those that it touched itself. Bad: Files are in conflict, or a check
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
//
// Those of a project that are being tried are one round: they share Main, Joined,
// the check and its Run, and get in together or not at all. The version before knows
// no rounds and takes them one by one; Joined leads each of them to the same commit.
type change struct {
	N               number.N
	Project, Commit string
	State           number.State // Why belongs to the latest result
	Files           []string     // in conflict
	Main, Joined    string       // the round joined with this main, to this commit; once good, Main is the one that has it
	Touched         []string     // by this change
	Ready           bool         // Joined needs no check
	Command         string       // of the check that runs, to be read
	Limit           int          // seconds, of the same
	Run, OnMain     number.N     // the check of Joined; the same on Main alone
	Again           time.Time    // not before
	Alone           bool         // was in a red round of several, and is tried by itself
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

// turn is the round of a project, and what its next step has to know.
type turn struct {
	round  []change
	result number.State // of the check that runs
	paused bool
}

// turns gives for each project the round that is being tried, otherwise those that
// can begin one.
func (l *Line) turns() (turns []turn, open bool) {
	l.record(func(a *storage.Act) {
		lines := map[string][]change{}
		for _, c := range changes.All(a) {
			if c.State.Is == number.Open {
				open = true
				lines[c.Project] = append(lines[c.Project], c)
			}
		}
		for _, line := range lines {
			t := turn{round: next(line)}
			if len(t.round) == 0 {
				continue
			}
			c := t.round[0]
			if run := max(c.Run, c.OnMain); run != 0 { // OnMain is the later one.
				report, _ := l.machines.Look(a, run)
				t.result = result(report, c.Command, c.Limit)
			} else if c.Ready {
				t.result.Is = number.Good
			}
			if c.OnMain == 0 && t.result.Is == number.Good {
				t.paused = l.house.Paused(a)
			}
			turns = append(turns, t)
		}
	})
	return turns, open
}

// next gives, of the open changes of a project, the round that is being tried.
// Without one it gives those whose Again has passed, the earliest first, and the
// oldest if that is equal. So one that has not waited yet, as a repair of main, goes
// before those that have. One that is Alone comes by itself when it is the first, and
// otherwise not at all.
func next(line []change) []change {
	tried := slices.DeleteFunc(slices.Clone(line), func(c change) bool { return !c.tried() })
	if len(tried) > 0 {
		return tried
	}
	due := slices.DeleteFunc(line, func(c change) bool { return time.Now().Before(c.Again) })
	slices.SortStableFunc(due, func(c, d change) int { return c.Again.Compare(d.Again) })
	if len(due) > 0 && due[0].Alone {
		return due[:1]
	}
	return slices.DeleteFunc(due, func(c change) bool { return c.Alone })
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

// step does what comes next for a round and records it. False: there is nothing
// to do until there is news. If the program ends before the record, the same step
// is taken again. Only the loop changes a record, so t is still what is recorded.
func (l *Line) step(t turn) bool {
	c := t.round[0]
	switch {
	case !c.tried():
		l.begin(t.round)
	case t.result.Is == number.Open:
		return false
	case t.result.Is == number.Bad && len(t.round) > 1:
		l.separate(t.round)
	case c.OnMain != 0 && t.result.Is == number.Good:
		l.refuse(c, c.State.Why)
	case c.OnMain != 0:
		l.wait(t.round, t.result.Why)
	case t.result.Is == number.Bad:
		l.tryMain(c, t.result.Why)
	case slices.ContainsFunc(t.round, func(c change) bool { return c.State.Why != "" }):
		// It is of an earlier try, and this one is green.
		l.record(func(a *storage.Act) { l.put(a, t.round, func(c *change) { c.State.Why = "" }) })
	case t.paused:
		return false
	default:
		l.move(t.round)
	}
	return true
}

// begin joins the first change that is due with the newest main and each other on
// top of the one before, and has the last commit checked, if that is needed. What Git
// says against the first is its own fault. Another that cannot be joined stays in
// line until it is the first, because what is before it is not on main yet.
func (l *Line) begin(due []change) {
	git := repository.At(due[0].Project)
	main, err := git.Main()
	if err != nil {
		l.refuse(due[0], err.Error())
		return
	}
	var round []change
	top := main
	for _, c := range due {
		has, err := git.Has(main, c.Commit)
		if has { // The others begin anew, because their Again is cleared.
			l.good([]change{c}, main)
			return
		}
		var joined string
		if err == nil {
			joined, c.Files, err = git.Join(top, c.Commit)
		}
		if err == nil && c.Files != nil {
			err = errors.New("Conflicts: " + strings.Join(c.Files, ", "))
		}
		if err == nil {
			c.Touched, err = git.Touched(joined)
		}
		if err == nil {
			top = joined
			round = append(round, c)
		} else if len(round) == 0 {
			l.refuse(c, err.Error())
			return
		}
	}
	check, err := git.Check(top, main, top)
	if err != nil && len(round) > 1 {
		l.separate(round)
		return
	}
	if err != nil {
		l.refuse(round[0], err.Error())
		return
	}
	l.record(func(a *storage.Act) {
		var run number.N
		if check.Run != "" {
			run = l.run(a, round[0].Project, top, check)
		}
		for _, c := range round {
			c.Main, c.Joined, c.Run, c.Ready = main, top, run, run == 0
			c.Command, c.Limit = check.Checks, check.Limit
			changes.Put(a, c.N, c)
		}
	})
}

// separate has each change of a red round tried alone. Nobody is told, because
// nothing is decided about any of them.
func (l *Line) separate(round []change) {
	l.record(func(a *storage.Act) {
		l.put(a, round, func(c *change) { c.Run, c.OnMain, c.Ready, c.Alone = 0, 0, false, true })
	})
}

// tryMain has main alone checked, after the check of the change was red for the
// reason why. It takes main's own checks, for the same files: a change could bring
// one that main cannot pass, and would then wait for ever for its own fault.
func (l *Line) tryMain(c change, why string) {
	check, err := repository.At(c.Project).Check(c.Main, c.Main, c.Joined)
	if errors.As(err, new(repository.NoCheck)) || err == nil && check.Run == "" { // counts as green
		l.refuse(c, why)
		return
	}
	if err != nil {
		l.wait([]change{c}, err.Error())
		return
	}
	c.State.Why, c.Command, c.Limit = why, check.Checks, check.Limit
	l.record(func(a *storage.Act) {
		l.stop(a, c)
		c.OnMain = l.run(a, c.Project, c.Main, check)
		changes.Put(a, c.N, c)
	})
}

// move puts a round that is green, or needs no check, on main, if main is still
// the one that it was joined with.
func (l *Line) move(round []change) {
	first := round[0]
	there, err := repository.At(first.Project).Move(first.Main, first.Joined)
	switch {
	case err != nil:
		l.wait(round, err.Error())
	case there:
		l.good(round, first.Joined)
	default:
		l.record(func(a *storage.Act) {
			l.put(a, round, func(c *change) { c.Run, c.Ready = 0, false })
			mainMoved(a, first.Project)
		})
		l.follow(first.Project)
	}
}

// wait lets the others go first, because the way to main is closed for no fault
// of this round. It is tried again later, and together with all that wait.
func (l *Line) wait(round []change, why string) {
	again := time.Now().Add(later)
	l.record(func(a *storage.Act) {
		l.put(a, round, func(c *change) {
			c.Run, c.OnMain, c.Ready, c.Alone = 0, 0, false, false
			c.State.Why, c.Again = why, again
		})
		l.tell(a, round)
	})
}

// good takes a round out of the line that main has, at the commit main.
func (l *Line) good(round []change, main string) {
	l.record(func(a *storage.Act) {
		l.put(a, round, func(c *change) { c.State, c.Main = number.State{Is: number.Good}, main })
		mainMoved(a, round[0].Project)
		l.tell(a, round)
	})
	l.follow(round[0].Project)
}

// refuse takes a change out of the line for its own fault. If it was in a red round,
// that is explained, and the others of it go together again.
func (l *Line) refuse(c change, why string) {
	l.record(func(a *storage.Act) {
		l.stop(a, c)
		c.State = number.State{Is: number.Bad, Why: why}
		changes.Put(a, c.N, c)
		if c.Alone {
			eachOpen(a, c.Project, func(c *change) { c.Alone = false })
		}
		l.changed(a, c.N)
	})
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
	eachOpen(a, project, func(c *change) { c.Again = time.Time{} })
}

// eachOpen does the same to every change of the project that is still in line.
func eachOpen(a *storage.Act, project string, do func(c *change)) {
	for _, c := range changes.All(a) {
		if c.State.Is == number.Open && c.Project == project {
			do(&c)
			changes.Put(a, c.N, c)
		}
	}
}

// put records what do makes of each change of a round, and stops the check that
// they share if it still runs.
func (l *Line) put(a *storage.Act, round []change, do func(c *change)) {
	l.stop(a, round[0])
	for _, c := range round {
		do(&c)
		changes.Put(a, c.N, c)
	}
}

// tell comes after all of the round is recorded, because whoever is told asks.
func (l *Line) tell(a *storage.Act, round []change) {
	for _, c := range round {
		l.changed(a, c.N)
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
