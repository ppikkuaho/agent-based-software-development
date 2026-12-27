// Package line decides whose turn it is and what the result of a check means. It
// has the records of the merge queue.
package line

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"core/housekeeping"
	"core/machines"
	"core/mergequeue/internal/repository"
	"core/number"
	"core/storage"
)

// Report is how a change stands, as the door describes it.
type Report struct {
	number.State
	Project string
	Main    string
	Files   []string
}

// change is all that is recorded of one, but for the round that it is in.
type change struct {
	N               number.N
	Project, Commit string
	State           number.State
	Main            string     // once good, the one that has it
	Touched         []string   // by this change, when it was last joined
	Waits           string     // why it waits because of main, if it does
	Again           time.Time  // not before
	Items           []number.N // that it was handed in for; none if that was before they were recorded
	Alone           bool       // was in a red round of several, and is tried by itself until the fault is found
	Dropped         bool       // so was the order of the item left in Items, before main had this
}

// round is those changes of a project that are being tried. They get in together
// or not at all. There is at most one for each project; an empty one is none.
type round struct {
	Changes      []number.N
	Main, Joined string   // joined with this main, to this commit
	Command      string   // of the check that runs, to be read
	Run, OnMain  number.N // the check of Joined, 0 if it needs none; once that is red, the same on Main alone
	Red          string   // how Run came out, while OnMain runs

	// After withdrawal only Joined and its members matter. Changes must be
	// empty so even an older queue cannot move main on their behalf.
	Cancelled []number.N
	Retry     time.Time // after a failed read of main
}

// check is the run that the round waits for, 0 if there is none.
func (r round) check() number.N { return max(r.Run, r.OnMain) } // OnMain is the later one.

var (
	changes = storage.Of[change]("mergequeue", "change")
	inLine  = changes.Where(func(c change) bool { return c.State.Is == number.Open })
	rounds  = storage.Of[round]("mergequeue", "round") // by project
	pending = rounds.Where(func(r round) bool { return len(r.Cancelled) != 0 })
)

// later is when a change is tried again that waits for no fault of its own and
// of which nobody tells us that main has moved.
const later = 10 * time.Minute

// Line is the door of the merge queue; what it does is described there.
type Line struct {
	store    *storage.Store
	machines machines.Door
	house    housekeeping.Door
	changed  func(a *storage.Act, n number.N)
	folder   func(project string) (string, error) // the person's own, or why there is none now
	news     chan struct{}                        // has room for one, so nobody waits to wake the loop
}

func New(s *storage.Store, m machines.Door, h housekeeping.Door, changed func(a *storage.Act, n number.N),
	folder func(project string) (string, error)) *Line {
	return &Line{s, m, h, changed, folder, make(chan struct{}, 1)}
}

func (l *Line) Take(project, folder string) (commit string, err error) {
	return repository.At(project).Take(folder, l.machines.BoxAt(project, folder))
}

func (l *Line) HandIn(a *storage.Act, project, commit string, item number.N) number.N {
	for _, c := range inLine.All(a) {
		if c.Project == project && c.Commit == commit {
			if !slices.Contains(c.Items, item) {
				c.Items = append(c.Items, item)
				changes.Put(a, c.N, c)
			}
			return c.N
		}
	}
	c := change{N: a.Number(), Project: project, Commit: commit, Items: []number.N{item}}
	changes.Put(a, c.N, c)
	a.After(l.wake)
	return c.N
}

func (l *Line) Withdraw(a *storage.Act, item number.N) (last number.N, there bool) {
	for _, c := range changes.All(a) {
		if !slices.Contains(c.Items, item) {
			continue
		}
		if c.State.Is != number.Bad {
			last = c.N
		}
		switch {
		case c.State.Is == number.Good || c.Dropped: // Nothing left to take back.
		case len(c.Items) > 1:
			c.Items = slices.DeleteFunc(c.Items, func(n number.N) bool { return n == item })
			changes.Put(a, c.N, c)
		default:
			l.takeBack(a, c)
		}
	}
	return last, last != 0
}

// takeBack takes a change out of the line at once, whatever the loop is doing with it. One
// that is bad already is not in line, and its builder keeps the reason that he knows. The
// round ends also without the change in it, because another there can have it below. Its
// changes are in line again. The check goes on, and nobody looks at it.
func (l *Line) takeBack(a *storage.Act, c change) {
	if r, _ := rounds.Get(a, c.Project); len(r.Changes) != 0 {
		rounds.Put(a, c.Project, round{Joined: r.Joined, Cancelled: r.Changes})
	}
	c.Dropped = true
	if c.State.Is == number.Bad {
		changes.Put(a, c.N, c)
		return
	}
	c.State = number.State{Is: number.Bad, Why: "taken back: its order was dropped"}
	changes.Put(a, c.N, c)
	explained(a, c)
	l.changed(a, c.N) // This comes back through Changed, which wakes the loop.
}

func (l *Line) Look(a *storage.Act, n number.N) (Report, bool) {
	c, ok := changes.Get(a, n)
	r := Report{State: c.State, Project: c.Project, Main: c.Main}
	tried, _ := rounds.Get(a, c.Project)
	switch {
	case c.State.Is == number.Good:
		r.Files = c.Touched
	case slices.Contains(tried.Changes, n):
		r.Why = tried.Red
		// The reason comes first, because a list shows only the first line.
		if check, _ := l.machines.Status(a, tried.check()); check.Is == number.Open && check.Why != "" {
			r.Why = strings.TrimSpace(check.Why + "\n" + tried.Red)
		}
	case c.State.Is == number.Open && !c.Again.IsZero():
		r.Why = "waits because of main, not because of this change\n" + c.Waits
	}
	return r, ok
}

// Main goes by the change that began to wait last, because main can have moved
// since the others did. One that is being tried does not wait. Nor does one without
// Again: main has moved since.
func (l *Line) Main(a *storage.Act, project string) number.State {
	tried, _ := rounds.Get(a, project)
	var last change
	for _, c := range inLine.All(a) {
		if c.Project == project && !slices.Contains(tried.Changes, c.N) && c.Again.After(last.Again) {
			last = c
		}
	}
	if last.Again.IsZero() {
		return number.State{Is: number.Good}
	}
	return number.State{Is: number.Bad, Why: last.Waits}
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

// loop takes one step after the other, as long as there is one. Then it waits for
// news, and while a change is open at most a second, for Again and the end of a
// pause. At first the folders catch up, because the program can end between a move
// and follow.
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
		t, open := l.next()
		if t != nil {
			l.step(*t)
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
	round
	changes []change            // of the round; without one, those that can begin one
	dropped map[string]number.N // without a round: the commits that nobody wants on main, and the order of each
	result  number.State        // of the check that has ended; good if none was needed
}

// next gives the turn of one project that has a step to take now, nil if none has. It is
// one and not all, because a step rests on what holds right before it: while the step of
// another project is in Git, this one can be paused or its change taken back. Go goes
// through a map in a changing order, so no project keeps another from its turn. One that is
// paused takes no step; open has the loop look again, so it goes on when the pause ends.
func (l *Line) next() (next *turn, open bool) {
	l.record(func(a *storage.Act) {
		lines := map[string][]change{}
		// Even when the last change was taken back, Git may have moved main.
		for _, r := range pending.All(a) {
			c, _ := changes.Get(a, r.Cancelled[0])
			lines[c.Project] = nil
			open = true
		}
		for _, c := range inLine.All(a) {
			open = true
			lines[c.Project] = append(lines[c.Project], c)
		}
		for project, line := range lines {
			if l.house.Paused(a, project) {
				continue
			}
			var t turn
			t.round, _ = rounds.Get(a, project)
			if len(t.Cancelled) != 0 {
				if time.Now().Before(t.Retry) {
					continue
				}
				for _, n := range t.Cancelled {
					c, _ := changes.Get(a, n)
					t.changes = append(t.changes, c)
				}
				next = &t
				return
			}
			if len(t.Changes) == 0 {
				if t.changes = due(line); len(t.changes) > 0 {
					t.dropped = dropped(a, project)
					next = &t
					return
				}
				continue
			}
			t.changes = slices.DeleteFunc(line, func(c change) bool { return !slices.Contains(t.Changes, c.N) })
			l.readResult(a, &t)
			if t.result.Is != number.Open {
				next = &t
				return
			}
		}
	})
	return next, open
}

// due gives, of the open changes of a project, those whose Again has passed, the
// earliest first, and the oldest if that is equal. So one that has not waited yet, as
// a repair of main, goes before those that have. One that is Alone comes by itself
// when it is the first, and otherwise not at all.
func due(line []change) []change {
	due := slices.DeleteFunc(line, func(c change) bool { return time.Now().Before(c.Again) })
	slices.SortStableFunc(due, func(c, d change) int { return c.Again.Compare(d.Again) })
	if len(due) > 0 && due[0].Alone {
		return due[:1]
	}
	return slices.DeleteFunc(due, func(c change) bool { return c.Alone })
}

// dropped gives the commits of the project whose order was dropped, and that order. The
// last change of a commit counts: whoever hands it in anew wants it.
func dropped(a *storage.Act, project string) map[string]number.N {
	orders := map[string]number.N{}
	for _, c := range changes.All(a) {
		switch {
		case c.Project != project:
		case c.Dropped:
			orders[c.Commit] = c.Items[0]
		default:
			delete(orders, c.Commit)
		}
	}
	return orders
}

// A red round of several is tried again one by one. Nobody gets its report.
func (t turn) redTogether() bool { return t.result.Is == number.Bad && len(t.changes) > 1 }

// readResult gives how a red check ended first, because a list shows only the
// first line, and the output of one that was stopped can look green.
func (l *Line) readResult(a *storage.Act, t *turn) {
	n := t.check()
	if n == 0 {
		t.result.Is = number.Good
		return
	}
	status, _ := l.machines.Status(a, n)
	t.result.Is = status.Is
	if status.Is != number.Bad || t.redTogether() {
		return
	}
	report, _ := l.machines.Look(a, n)
	t.result.Why = strings.TrimSpace(t.Command + ": " + report.Why + "\n" + report.Output)
}

// step does what comes next for a round and records it. If the program ends before
// the record, the same step is taken again. A change can be taken back meanwhile, so t
// can be old by then: whatever is written over is read anew in the same act.
func (l *Line) step(t turn) {
	switch {
	case len(t.Cancelled) != 0:
		l.reconcile(t)
	case len(t.Changes) == 0:
		l.begin(t.changes, t.dropped)
	case t.redTogether():
		l.separate(t.changes, nil)
	case t.OnMain != 0 && t.result.Is == number.Good:
		l.refuse(t.changes[0], t.Red, nil)
	case t.OnMain != 0:
		l.wait(t.changes, t.result.Why)
	case t.result.Is == number.Bad:
		l.tryMain(t)
	default:
		l.move(t)
	}
}

// begin joins the first change that is due with the newest main and each other on
// top of the one before, and has the last commit checked, if that is needed. A main
// that cannot be read is no change's fault, so all wait together. What Git says after
// that against the first is its own fault. Another that cannot be joined stays in
// line until it is the first, because what is before it is not on main yet. One that
// would bring a commit of dropped cannot be joined either.
func (l *Line) begin(due []change, dropped map[string]number.N) {
	git := repository.At(due[0].Project)
	main, err := git.Main()
	if err != nil {
		l.wait(due, err.Error())
		return
	}
	var fit []change
	top := main
	for _, c := range due {
		has, err := git.Has(main, c.Commit)
		if has { // The others begin anew, because their Again is cleared.
			l.good([]change{c}, main)
			return
		}
		if err == nil {
			err = bringsNone(git, dropped, top, c.Commit)
		}
		var joined string
		var conflicts []string
		if err == nil {
			joined, conflicts, err = git.Join(top, c.Commit)
		}
		if err == nil && conflicts != nil {
			err = errors.New("Conflicts: " + strings.Join(conflicts, ", "))
		}
		if err == nil {
			c.Touched, err = git.Touched(joined)
		}
		if err == nil {
			top = joined
			fit = append(fit, c)
		} else if len(fit) == 0 {
			l.refuse(c, err.Error(), dropped)
			return
		}
	}
	check, err := git.Check(top, main, top)
	if err != nil && len(fit) > 1 {
		l.separate(fit, dropped)
		return
	}
	if err != nil {
		l.refuse(fit[0], err.Error(), dropped)
		return
	}
	l.recordIfCurrent(fit, dropped, func(a *storage.Act) {
		r := round{Main: main, Joined: top, Command: check.Checks}
		if check.Run != "" {
			r.Run = l.run(a, fit[0].Project, top, check)
		}
		for _, c := range fit {
			r.Changes = append(r.Changes, c.N)
			now, _ := changes.Get(a, c.N)
			now.Touched = c.Touched
			changes.Put(a, c.N, now)
		}
		rounds.Put(a, fit[0].Project, r)
	})
}

// bringsNone is an error if commit would bring one of dropped to top. It names the newest,
// because whoever leaves that out leaves out all below it too, also work of an order that
// lives. The way out picks the builder's own commits: a rebase would bring those that he
// has merged from main once more, also what main has taken back since.
func bringsNone(git repository.Repository, dropped map[string]number.N, top, commit string) error {
	brings, err := git.Brings(top, commit)
	if err != nil {
		return err
	}
	for _, b := range brings {
		if order, is := dropped[b]; is {
			return fmt.Errorf(`it has work of %d, which was dropped: commit %s
To leave it out, with all that lies below it: git checkout --detach origin/main && git cherry-pick --no-merges %[3]s ^%[2]s ^origin/main
What a merge itself changed is not in it then.
If this order needs it: git rebase --no-ff origin/main
Then hand in again.`, order, b, commit)
		}
	}
	return nil
}

// separate has each change of a red round tried alone. Nobody is told, because
// nothing is decided about any of them.
func (l *Line) separate(round []change, excluded map[string]number.N) {
	l.recordIfCurrent(round, excluded, func(a *storage.Act) { end(a, round, func(c *change) { c.Alone = true }) })
}

// tryMain has main alone checked, after the check of a single change was red. It
// takes main's own checks, for the same files: a change could bring one that main
// cannot pass, and would then wait for ever for its own fault.
func (l *Line) tryMain(t turn) {
	c := t.changes[0]
	check, err := repository.At(c.Project).Check(t.Main, t.Main, t.Joined)
	if errors.Is(err, repository.NoCheck) || err == nil && check.Run == "" { // counts as green
		l.refuse(c, t.result.Why, nil)
		return
	}
	if err != nil {
		l.wait(t.changes, err.Error())
		return
	}
	r := t.round
	r.Red, r.Command = t.result.Why, check.Checks
	l.recordIfCurrent(t.changes, nil, func(a *storage.Act) {
		r.OnMain = l.run(a, c.Project, r.Main, check)
		rounds.Put(a, c.Project, r)
	})
}

// reconcile settles a cancelled round before its survivors can be tried
// again. Only the exact join counts: a commit can be handed in anew.
func (l *Line) reconcile(t turn) {
	project := t.changes[0].Project
	git := repository.At(project)
	main, err := git.Main()
	var there bool
	if err == nil {
		there, err = git.Has(main, t.Joined)
	}
	if err != nil {
		// Keep the evidence, but let other projects go ahead in the meantime.
		if t.Retry.IsZero() {
			log.Printf("cannot tell whether %s has %s on main: %v", project, t.Joined, err)
		}
		t.Retry = time.Now().Add(time.Second)
		l.record(func(a *storage.Act) { rounds.Put(a, project, t.round) })
		return
	}
	if there {
		l.good(t.changes, t.Joined)
		return
	}
	l.record(func(a *storage.Act) { rounds.Put(a, project, round{}) })
}

// move puts a round that is green, or needs no check, on main, if main is still
// the one that it was joined with.
func (l *Line) move(t turn) {
	project := t.changes[0].Project
	there, err := repository.At(project).Move(t.Main, t.Joined)
	switch {
	case err != nil:
		l.wait(t.changes, err.Error())
	case there:
		l.good(t.changes, t.Joined)
	default:
		l.record(func(a *storage.Act) {
			if r, _ := rounds.Get(a, project); len(r.Cancelled) == 0 {
				rounds.Put(a, project, round{})
			}
			mainMoved(a, project)
		})
		l.follow(project)
	}
}

// wait lets the others go first, because the way to main is closed for no fault
// of this round. It is tried again later, and together with all that wait. If it was
// in a red round, that is explained: main is the fault.
func (l *Line) wait(round []change, why string) {
	again := time.Now().Add(later)
	l.recordIfCurrent(round, nil, func(a *storage.Act) {
		ended := end(a, round, func(c *change) { c.Waits, c.Again = why, again })
		explained(a, round[0])
		l.tell(a, ended)
	})
}

// good takes a round out of the line that main has, at the commit main.
func (l *Line) good(round []change, main string) {
	l.record(func(a *storage.Act) {
		ended := end(a, round, func(c *change) { c.State, c.Main = number.State{Is: number.Good}, main })
		mainMoved(a, round[0].Project)
		l.tell(a, ended)
	})
	l.follow(round[0].Project)
	l.forget(round[0].Project)
}

// refuse takes a change out of the line for its own fault. If it was in a red round,
// that is explained: the change is the fault.
func (l *Line) refuse(c change, why string, excluded map[string]number.N) {
	l.recordIfCurrent([]change{c}, excluded, func(a *storage.Act) {
		ended := end(a, []change{c}, func(c *change) { c.State = number.State{Is: number.Bad, Why: why} })
		explained(a, c)
		l.tell(a, ended)
	})
}

// explained has the changes of a red round go together again, once c, tried alone,
// has shown the fault, itself or main, or was taken back.
func explained(a *storage.Act, c change) {
	if c.Alone {
		eachOpen(a, c.Project, func(c *change) { c.Alone = false })
	}
}

// follow brings the person's folder to the newest main, once it is recorded that
// main has moved. If that fails the next move tries again, and the change that
// moved main is good all the same. So the reason only goes to the log.
func (l *Line) follow(project string) {
	folder, err := l.folder(project)
	if err != nil {
		log.Printf("no folder follows main: %v", err)
		return
	}
	if err := repository.At(project).Follow(folder); err != nil {
		log.Printf("the folder %s stays behind main: %v", folder, err)
	}
}

// forget removes the names under which commits were kept that main has now. What
// stays behind, also after a kill, goes the next time. So an error only goes to the log.
func (l *Line) forget(project string) {
	if err := repository.At(project).Forget(); err != nil {
		log.Printf("the names of the changes that main has stay in %s: %v", project, err)
	}
}

// mainMoved has all that wait in the project tried again at once.
func mainMoved(a *storage.Act, project string) {
	eachOpen(a, project, func(c *change) { c.Waits, c.Again = "", time.Time{} })
}

// eachOpen does the same to every change of the project that is still in line.
func eachOpen(a *storage.Act, project string, do func(c *change)) {
	for _, c := range inLine.All(a) {
		if c.Project == project {
			do(&c)
			changes.Put(a, c.N, c)
		}
	}
}

// end ends the round of the project, if there is one, and records what do makes of
// each of the changes tried, read anew. It gives those that it has recorded: one that
// was taken back meanwhile stays so, unless main has it, because that is the truth.
func end(a *storage.Act, tried []change, do func(c *change)) (ended []change) {
	rounds.Put(a, tried[0].Project, round{})
	for _, c := range tried {
		now, _ := changes.Get(a, c.N)
		was := now.State.Is
		do(&now)
		if was == number.Open || now.State.Is == number.Good {
			changes.Put(a, now.N, now)
			ended = append(ended, now)
		}
	}
	return ended
}

// tell comes after all that ended are recorded, because whoever is told asks.
func (l *Line) tell(a *storage.Act, ended []change) {
	for _, c := range ended {
		l.changed(a, c.N)
	}
}

// run has the check run on the files of commit. The folder has the name of the
// commit, because Machines gives the same folder for the same name.
func (l *Line) run(a *storage.Act, project, commit string, check repository.Check) number.N {
	folder := l.machines.Folder(a, project, "check-"+commit, commit)
	return l.machines.Run(a, folder, check.Run, machines.Check, 0)
}

// A withdrawal can cancel a round without taking back any of its members.
// Before there is a round, check the exclusions used to join or refuse as
// well: a withdrawal can add one and a new hand-in can lift one.
func (l *Line) recordIfCurrent(tried []change, excluded map[string]number.N, do func(a *storage.Act)) {
	l.record(func(a *storage.Act) {
		project := tried[0].Project
		r, _ := rounds.Get(a, project)
		if len(r.Cancelled) != 0 || excluded != nil && !maps.Equal(excluded, dropped(a, project)) {
			return
		}
		for _, c := range tried {
			if now, _ := changes.Get(a, c.N); now.State.Is != number.Open {
				return
			}
		}
		do(a)
	})
}

func (l *Line) record(do func(a *storage.Act)) {
	l.store.Act(func(a *storage.Act) error { do(a); return nil })
}
