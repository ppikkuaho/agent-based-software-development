package execution

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const (
	// The owner asked for a check about once a minute that every open
	// assignment is being worked on (D68; 2026-12-23).
	regular = time.Minute
	// How soon a recorded change or the end of a landing is noticed. This is
	// the queue client's own cadence (landing/submit.py:137).
	cadence = 2 * time.Second
	// How many orders the planner should have ready (owner, 2026-12-23:
	// start with 4 and adjust). It is no grant of slots.
	reserve = 4
)

// Settings are the project's production paths and what can be tuned while it
// runs. They are recorded once when production begins, so that any agent's
// command can set off the next step, in the same environment and not in that
// agent's own. The file can be edited; the next start reads it.
type Settings struct {
	Home, SDK, Modules, Authority, QueueState, Path string

	Roles       map[string]RoleSetting `json:",omitempty"`
	OrdersAhead int                    `json:",omitempty"`
}

func settingsPath(p project.Project) (string, error) {
	dir, err := p.ExistingOperations()
	return filepath.Join(dir, "settings.json"), err
}

func ReadSettings(p project.Project) (Settings, error) {
	var set Settings
	name, err := settingsPath(p)
	if err != nil {
		return set, err
	}
	f, err := os.Open(name)
	if err != nil {
		return set, err
	}
	defer f.Close()
	// Another build may have written a field or a role that this one does not know.
	if err = json.NewDecoder(f).Decode(&set); err != nil {
		return set, fmt.Errorf("%s: %w", name, err)
	}
	return set, nil
}

// Record keeps the first settings. Changing them later is an edit of the file.
func (set Settings) Record(p project.Project) error {
	name, err := settingsPath(p)
	if err != nil {
		return err
	}
	if _, err = os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	set.Roles, set.OrdersAhead = standard(), reserve
	return saveJSON(filepath.Dir(name), filepath.Base(name), set)
}

// Continue follows every change that can make work ready and the end of every
// job. It makes sure that a process looks at the project and does not wait for
// it. If that process cannot start, the change stays recorded for the next one.
func Continue(p project.Project) {
	_, err := ReadSettings(p)
	if errors.Is(err, os.ErrNotExist) {
		return // No ordinary production here.
	}
	if err == nil {
		_, err = detach(p, "watch", p.Workspace)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gui2: recorded, but production does not continue yet:", err)
	}
}

// Merge makes sure that a process looks at the commits in line for main.
func Merge(p project.Project) error {
	cmd, err := detach(p, "merge", p.Workspace)
	if err == nil {
		go func() { _ = cmd.Wait() }() // The looking process lives long enough to leave a zombie.
	}
	return err
}

// detach starts another gui2 command that outlives this one.
func detach(p project.Project, args ...string) (*exec.Cmd, error) {
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(dir, "continue.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	path := os.Getenv("PATH")
	if set, err := ReadSettings(p); err == nil {
		path = set.Path
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(bin), "gui2"), args...)
	cmd.Dir, cmd.Stderr = p.Workspace, log
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + path, "TZ=Europe/Helsinki"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

var errLooking = errors.New("another process is looking")

// Watch is the one process that looks at a project. It stays while an
// assignment is open, a landing is under way or a message is not taken yet.
// Each ticket runs in a process of its own, so nothing here ends a worker.
func (r Runner) Watch(land func(*work.Store, work.Attempt) error) error {
	dir, err := r.Project.Operations()
	if err != nil {
		return err
	}
	s, err := work.Open(r.Project)
	if err != nil {
		return err
	}
	defer s.Close()
	commits, err := s.Commits()
	if err != nil {
		return err
	}
	name := filepath.Join(dir, "continue.lock")
	w := &watcher{Runner: r, dir: dir, s: s, land: land, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
	for {
		lock, err := lockJob(name, errLooking)
		if errors.Is(err, errLooking) {
			time.Sleep(50 * time.Millisecond) // Unattended may only be asking.
			lock, err = lockJob(name, errLooking)
		}
		if errors.Is(err, errLooking) {
			return nil // That process sees the change in the store.
		}
		if err != nil {
			return err
		}
		seen, err := w.run(commits)
		lock.Close()
		if err != nil {
			return err
		}
		// A change recorded since the last look found the lock held.
		if n, err := commits(); err != nil || n == seen {
			return err
		}
	}
}

type watcher struct {
	Runner
	dir            string
	s              *work.Store
	land           func(*work.Store, work.Attempt) error
	running, tried map[string]bool // what this process has started
	ended          chan ended
	again          bool      // what ended in order may have been refused and still be due
	checked        time.Time // the last regular check
	noted          time.Time // the last background check that a look can have seen
}

type ended struct {
	key    string
	failed bool
}

func (w *watcher) run(commits func() (int64, error)) (seen int64, err error) {
	for {
		if seen, err = commits(); err != nil {
			return seen, err
		}
		if time.Since(w.checked) >= regular {
			// Try again what failed, in case its reason is gone.
			w.checked = time.Now()
			clear(w.tried)
			w.again = false
			// A message that finds its conversation locked by tidy goes right after.
			err = errors.Join(w.tidy(), w.resumeCut(), notifyAll(w.Project, w.s))
			// Main may pass by now, a pause may be over, or a merge was killed.
			due, problem := merging.Waiting(w.s, w.dir)
			if due && problem == nil {
				problem = Merge(w.Project)
			}
			err = errors.Join(err, problem)
		}
		w.noted = runs(w.dir).Noted()
		open, landing, problem := w.look()
		held, unread := w.s.PendingRecipients()
		inLine, unasked := w.s.MergeDue()
		err = errors.Join(err, problem, unread, unasked)
		if err != nil {
			fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), err)
		}
		if !open && !landing && !inLine && !w.again && len(w.running) == 0 && len(held) == 0 {
			return seen, nil
		}
		for n := seen; n == seen; {
			select {
			case what := <-w.ended:
				// Whatever it left is in the store. If it never started, only
				// the regular check tries it again. A refusal waits for that check
				// also in a quiet project; a failure was told and does not.
				delete(w.running, what.key)
				w.tried[what.key] = true
				w.again = w.again || !what.failed
				n = seen - 1
				continue
			case <-time.After(cadence):
			}
			if landing || time.Since(w.checked) >= regular {
				break
			}
			if n, err = commits(); err != nil {
				return seen, err
			}
			if !runs(w.dir).Noted().Equal(w.noted) {
				break // Work does not hold it.
			}
		}
	}
}

// tidy removes the worktrees of closed stages, except where an agent has its
// turn. A message brings one back.
func (w *watcher) tidy() error {
	done, problem := w.s.Done()
	for _, d := range done {
		root, lock := development.ReviewRoot(d.Evidence), initialLock(w.dir, d.Job)
		if d.Root != "" {
			root, lock = d.Root, lockPath(w.dir, d.Root)
		} else if d.Decision != "" {
			root = development.RecheckRoot(w.dir, d.Decision)
		}
		if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
			continue
		}
		held, err := lockJob(lock, work.ErrOwned)
		if errors.Is(err, work.ErrOwned) {
			continue
		}
		if err == nil {
			err = development.Remove(w.Project, root, w.Authority)
			held.Close()
		}
		if err != nil {
			problem = errors.Join(problem, fmt.Errorf("worktree %s: %w", root, err))
		}
	}
	return problem
}

// look goes once over what is under way and then starts what is ready. It
// decides nothing: it repeats no landing, replaces no worker and judges no
// result.
func (w *watcher) look() (open, landing bool, problem error) {
	if paused, err := w.s.Paused(); err != nil || paused {
		return false, false, err
	}
	unfinished, err := w.s.Unfinished()
	if err != nil {
		return false, false, err
	}
	lost, err := w.s.Lost()
	problem = errors.Join(problem, err)
	for _, l := range lost {
		_, err = tell(w.Project, w.s, l.Worker, aboutLost(l), taken(l))
		problem = errors.Join(problem, err)
	}
	for _, a := range unfinished {
		switch {
		case a.Receipt == nil:
			open = true
			err = w.attendTicket(a)
		case a.Observation != nil:
			// It could not be returned to its implementer before the next release.
			if halted, e := w.s.Halted(a.Ticket); halted || e != nil {
				problem = errors.Join(problem, e)
				continue
			}
			err = w.tellCoordinator(aboutRefused(a.Attempt), notMerged(a.Attempt, a.Observation.Failure, evidence(w.dir, *a.Observation)))
		default:
			key := "landing " + name(a.Attempt)
			if w.tried[key] {
				open = true // Until the regular check offers it again.
				continue
			}
			if err = w.land(w.s, a.Attempt); err == nil {
				landing = true
				continue
			}
			if errors.Is(err, work.ErrPaused) || errors.Is(err, work.ErrHalted) {
				continue // The end of either is a change.
			}
			if _, e := w.s.Landing(a.Attempt); errors.Is(e, work.ErrNotQueued) {
				w.tried[key], open = true, true
				err = w.tellCoordinator("unoffered "+name(a.Attempt), notOffered(a.Attempt, err))
			} else {
				err = w.tellCoordinator("unconfirmed "+name(a.Attempt), unconfirmed(a.Attempt, err, w.Project.Workspace))
			}
		}
		problem = errors.Join(problem, err)
	}
	owed, err := w.s.Owed()
	problem = errors.Join(problem, err)
	for _, o := range owed {
		open = true
		problem = errors.Join(problem, w.attendRole(o))
	}
	judged, err := w.s.Judgments()
	problem = errors.Join(problem, err)
	for _, j := range judged {
		text := judgment(j, w.Project.Workspace)
		if j.To == "manager" {
			_, err = tell(w.Project, w.s, w.Project.Manager, j.Fact, text)
		} else {
			err = w.tellCoordinator(j.Fact, text)
		}
		problem = errors.Join(problem, err)
	}
	// An agent that is already there gets its next assignment as a message, when
	// the next look finds that it owes it.
	starts, err := w.s.Assign()
	problem = errors.Join(problem, err)
	for _, f := range starts {
		problem = errors.Join(problem, w.start("job", f.Job, "job "+f.Job))
	}
	// In the middle of a turn the planner may already be preparing more. Look at
	// its lock before the orders.
	busy, err := ownerLive(initialLock(w.dir, work.Planner))
	ready, problems := w.s.Ready(w.tried)
	problem = errors.Join(problem, problems)
	if !busy && err == nil && problems == nil {
		problem = errors.Join(problem, w.replenish(ready))
	}
	for _, order := range ready.Ready {
		problem = errors.Join(problem, w.start("ticket", order.Ticket, order.Key()))
	}
	return open, landing, problem
}

// start runs what is due in a process of its own, once until the next regular
// check. That process makes the claim.
func (w *watcher) start(kind, id, key string) error {
	if w.running[key] || w.tried[key] {
		return nil
	}
	cmd, err := detach(w.Project, kind, w.Project.Workspace, id)
	if err != nil {
		return err
	}
	w.running[key] = true
	go func() {
		w.ended <- ended{key, cmd.Wait() != nil}
	}()
	return nil
}

// replenish asks the planner for more orders, once until it answers.
func (w *watcher) replenish(ready work.Supply) error {
	d, ahead, err := demand(w.Project, w.s, ready)
	if d == nil || err != nil {
		return err
	}
	_, err = tell(w.Project, w.s, d.Planner, aboutOrders(d), wanted(*d, ahead, w.Project.Workspace))
	return err
}

func demand(p project.Project, s *work.Store, ready work.Supply) (d *work.Demand, ahead int, err error) {
	set, err := ReadSettings(p)
	if err != nil {
		return nil, 0, err
	}
	ahead = cmp.Or(set.OrdersAhead, reserve)
	d, err = s.Demand(ready, ahead)
	return d, ahead, err
}

// What a notice is about, so that a look and Untold mean the same one.
func aboutLost(l work.Lost) string       { return "taken " + l.Ticket }
func aboutRefused(a work.Attempt) string { return "refused " + name(a) }
func aboutOrders(d *work.Demand) string  { return "orders " + d.Fact }

// Untold says whether a look would tell somebody something new, bring a waiting
// message or give a role its next assignment. It asks a snapshot, and last: it
// tells and assigns there, by the rules of the real look, and nobody hears of
// it. What a look does about work that is already under way is not asked here.
func Untold(p project.Project, s *work.Store) (bool, error) {
	held, err := s.PendingRecipients()
	if err != nil {
		return false, err
	}
	for _, m := range held {
		// Only the user starts the manager, and nothing reaches a deleted session.
		if m.Recipient() != p.Manager && !strings.HasPrefix(m.Problem, sessions.Gone) {
			return true, nil
		}
	}
	coordinator, err := s.Coordinator()
	if err != nil {
		return false, err
	}
	if coordinator == nil {
		coordinator = &p.Manager
	}
	type notice struct {
		to    project.Session
		about string
	}
	var due []notice
	lost, err := s.Lost()
	if err != nil {
		return false, err
	}
	for _, l := range lost {
		due = append(due, notice{l.Worker, aboutLost(l)})
	}
	unfinished, err := s.Unfinished()
	if err != nil {
		return false, err
	}
	for _, a := range unfinished {
		if halted, err := s.Halted(a.Ticket); err != nil {
			return false, err
		} else if a.Observation != nil && !halted {
			due = append(due, notice{*coordinator, aboutRefused(a.Attempt)})
		}
	}
	judged, err := s.Judgments()
	if err != nil {
		return false, err
	}
	for _, j := range judged {
		to := *coordinator
		if j.To == work.Manager {
			to = p.Manager
		}
		due = append(due, notice{to, j.Fact})
	}
	for _, n := range due {
		if told, err := s.Tell(n.to, n.about, ""); told || err != nil {
			return told, err
		}
	}
	starts, problem := s.Assign()
	owed, err := s.Owed()
	if len(starts)+len(owed) > 0 || problem != nil || err != nil {
		return len(starts)+len(owed) > 0, errors.Join(problem, err)
	}
	ready, err := s.Ready(nil)
	if err != nil {
		return false, nil // As in a look: the page has the reason beside the order.
	}
	d, _, err := demand(p, s, ready)
	if d == nil || err != nil {
		return false, nil // The page names settings that cannot be read.
	}
	return s.Tell(d.Planner, aboutOrders(d), "")
}

func name(a work.Attempt) string { return fmt.Sprintf("%s/%d", a.Ticket, a.Number) }

// idle says that no process holds an assignment, and that it is still open and
// not waiting. Its worker stopped, or it and its runner died. Ask Work after the
// lock: a runner lets go only when what its worker did is recorded.
func idle(s *work.Store, dir string, a work.Outstanding) (bool, error) {
	live, err := ownerLive(lockPath(dir, rootOf(dir, a)))
	if live || err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	err = s.MayRun(a.Attempt)
	if work.Refused(err) || errors.Is(err, work.ErrAttempt) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if inLine, err := s.InLine(a.Attempt); inLine || err != nil {
		return false, err
	}
	message, err := s.Waiting(a.Attempt)
	return message == 0, err
}

// idleRole is the same for a role. A question it asked counts as waiting.
func idleRole(s *work.Store, dir string, o work.Owed) (bool, error) {
	live, err := ownerLive(initialLock(dir, o.Job))
	if live || err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	owed, err := s.Owed()
	if err != nil || !slices.ContainsFunc(owed, func(now work.Owed) bool { return now.Job == o.Job && now.Decision == o.Decision }) {
		return false, err
	}
	if o.Session == nil {
		return true, nil
	}
	asked, err := s.OwedAnswer(*o.Session)
	return !asked, err
}

func (w *watcher) attendTicket(a work.Outstanding) error {
	var worker *project.Session
	if a.Target != nil {
		worker = &a.Target.Session
	}
	if a.Number > 1 && worker != nil {
		// The attempt before can be that of somebody it was taken from.
		_, err := w.s.Target(work.Attempt{Ticket: a.Ticket, Number: a.Number - 1}, *worker)
		if err == nil {
			_, err = Return(w.Project, w.s, a.Attempt, *worker)
		}
		if err != nil && !errors.Is(err, work.ErrAttempt) {
			return err
		}
	}
	// The lock before the checks: what an agent began, it began before it stopped.
	free, err := idle(w.s, w.dir, a)
	busy := false
	if err == nil && worker != nil {
		busy, err = w.background(a)
	}
	if busy || !free || err != nil {
		return err
	}
	return w.attend(name(a.Attempt), fmt.Sprintf("ticket %s (attempt %d)", a.Ticket, a.Number), worker, reminder(a.Attempt), false)
}

func runs(dir string) development.GoCheck {
	return development.GoCheck{Runs: filepath.Join(dir, "runs")}
}

// background sees to the checks that an implementer began in the background. As
// long as one has not ended, or its end may still have to be told, the
// assignment is not idle, unless collecting it has failed for some time.
func (w *watcher) background(a work.Outstanding) (busy bool, err error) {
	begun, err := runs(w.dir).Background(a.Target.Root, a.Number)
	if err != nil {
		return true, err
	}
	for _, b := range begun {
		if b.Outcome == "" {
			busy = busy || b.Followed || !b.Stuck
			if !b.Followed {
				err = errors.Join(err, w.start("follow", b.Run, "follow "+b.Run))
			}
			continue
		}
		// The look can have read the ticket before it was submitted.
		open := w.s.MayRun(a.Attempt)
		if work.Refused(open) || errors.Is(open, work.ErrAttempt) {
			return true, err
		}
		if open != nil {
			return true, errors.Join(err, open)
		}
		told, e := tell(w.Project, w.s, a.Target.Session, "checked "+b.Run, checkEnded(b))
		if told || e != nil {
			busy, err = true, errors.Join(err, e)
			continue // The next look finds it told, or repeats it after a pause.
		}
		err = errors.Join(err, runs(w.dir).Forget(a.Target.Root, b.Run))
	}
	return busy, err
}

// Follow runs a background check from where it is to its end. Another process
// may do so already.
func (r Runner) Follow(run string, checks development.GoCheck) error {
	s, err := work.Open(r.Project)
	if err != nil {
		return err
	}
	paused, err := s.Paused()
	s.Close()
	if err != nil {
		return err
	}
	if paused {
		return refused("check "+run, work.ErrPaused)
	}
	followed, err := checks.Follow(r.Project.Workspace, run)
	if followed {
		Continue(r.Project) // The process that started this one can be gone.
	}
	return err
}

func (w *watcher) attendRole(o work.Owed) error {
	if o.Session != nil && o.Decision != "" {
		if _, err := tell(w.Project, w.s, *o.Session, "assigned "+o.Decision, assigned(o, w.Project.Workspace)); err != nil {
			return err
		}
	}
	if free, err := idleRole(w.s, w.dir, o); !free || err != nil {
		return err
	}
	return w.attend(o.Job+" "+o.Decision, duty(o), o.Session, roleReminder(o, w.Project.Workspace), false)
}

// attend reminds an agent that stopped once. If it stops again, or cannot be
// reached, the coordinator decides. New help from an agent earns one new
// reminder, and so does the end of a background check. Other notices never do.
// The same holds for a turn that was cut off, with another text.
func (w *watcher) attend(name, what string, agent *project.Session, text string, cut bool) error {
	if agent == nil {
		return w.tellCoordinator("unreachable "+name, unreachable(what, "its start did not confirm a session"))
	}
	if now, err := sessions.WasCutOff(*agent); now != cut || err != nil {
		return err // The regular look sees to a turn that was cut off.
	}
	heard, err := w.s.Heard(*agent)
	if err != nil {
		return err
	}
	about := fmt.Sprintf("%s after %d", name, heard)
	held, err := w.s.Pending(*agent)
	if err != nil {
		return err
	}
	// Other input does not say that a turn was cut off.
	if len(held) == 0 || cut {
		if told, err := tell(w.Project, w.s, *agent, "stopped "+about, text); told || err != nil {
			return err
		}
	}
	to, err := w.s.Coordinator()
	if err != nil {
		return err
	}
	if to == nil || *to == *agent { // It cannot decide about itself.
		to = &w.Project.Manager
	}
	news, words := "stopped ", stoppedAgain(what, *agent)
	if len(held) != 0 {
		if held[0].Problem == "" {
			return nil // It is about to take this.
		}
		news, words = "unreachable ", unreachable(what, held[0].Problem)+" "+transcript(*agent)
	}
	_, err = tell(w.Project, w.s, *to, news+about, words)
	return err
}

// resumeCut lets every conversation without a window go on whose turn was cut
// off, whatever it was about, except on a ticket that was taken from it.
func (w *watcher) resumeCut() error {
	lost, err := w.s.Lost()
	if err != nil {
		return err
	}
	peers, problem := w.s.Peers(w.Project.Manager)
	for _, p := range slices.Backward(peers) { // The last attempt names the work.
		c, err := recalled(recallPath(w.dir, p.Session))
		if errors.Is(err, os.ErrNotExist) || slices.ContainsFunc(lost, func(l work.Lost) bool { return l.Worker.ID == p.Session }) {
			continue
		}
		busy, cut := false, false
		if err == nil {
			busy, err = ownerLive(c.Lock)
		}
		if err == nil && !busy {
			cut, err = sessions.WasCutOff(*c.Resume)
		}
		if cut {
			// If this fails, so does the turn, and that is told.
			activity, _ := sessions.Inspect(*c.Resume, c.Directory)
			err = w.attend("turn "+p.Session, "the work of "+p.Role, c.Resume, cutOff(activity.CutOff), true)
		}
		problem = errors.Join(problem, err)
	}
	return problem
}

// Return tells the original implementer that its ticket came back.
func Return(p project.Project, s *work.Store, next work.Attempt, worker project.Session) (bool, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return false, err
	}
	l, err := s.Landing(work.Attempt{Ticket: next.Ticket, Number: next.Number - 1})
	if err != nil {
		return false, err
	}
	return tell(p, s, worker, "returned "+name(next), returned(next, l, evidence(dir, *l.Observation)))
}

func tell(p project.Project, s *work.Store, to project.Session, about, text string) (bool, error) {
	told, err := s.Tell(to, about, text)
	if errors.Is(err, work.ErrPaused) {
		return true, nil // Nothing is told during a pause. The next look repeats it.
	}
	if told {
		Notify(p, s, to)
	}
	return told, err
}

// tellCoordinator reaches the manager as long as there is no coordinator.
func (r Runner) tellCoordinator(s *work.Store, about, text string) error {
	to, err := s.Coordinator()
	if err != nil {
		return err
	}
	if to == nil {
		to = &r.Project.Manager
	}
	_, err = tell(r.Project, s, *to, about, text)
	return err
}

func (w *watcher) tellCoordinator(about, text string) error {
	return w.Runner.tellCoordinator(w.s, about, text)
}

// Ticket runs one ready order from its claim to the end of its worker's turn.
// A refused claim is no news and no failure: the watcher tries again what is
// still due. A start that failed is news, and sets off nothing more.
func (r Runner) Ticket(ticket string, base func() (string, error)) error {
	s, err := work.Open(r.Project)
	if err != nil {
		return err
	}
	defer s.Close()
	revision, err := s.ProductionOrder(ticket)
	if err != nil {
		return err
	}
	run, err := r.Start(ticket, revision, base)
	if err != nil && (run.NotStarted || run.Assignment.Ticket == "") {
		if work.Refused(err) || errors.Is(err, work.ErrAttempt) { // Or it was taken before its agent started.
			return refused("ticket "+ticket, err)
		}
		return errors.Join(err, r.tellCoordinator(s, "unstarted "+ticket+" "+revision, notStarted("Ticket "+ticket, err, r.Project.Workspace)))
	}
	Continue(r.Project)
	return err
}

// refused leaves the reason in the log and ends the process in order. That is
// how the watcher tells a refusal from a failure.
func refused(what string, err error) error {
	fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), what, "was refused:", err)
	return nil
}

// Unattended tells a returning manager what is unfinished with nobody at work
// on it, when nobody is looking either. It starts nothing: opening a terminal
// does not restart production.
func Unattended(p project.Project) error {
	if _, err := ReadSettings(p); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return err
	}
	lock, err := lockJob(filepath.Join(dir, "continue.lock"), errLooking)
	if errors.Is(err, errLooking) {
		return nil
	}
	if err != nil {
		return err
	}
	lock.Close()
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	var open []string
	about := "unattended"
	add := func(what string, agent *project.Session) error {
		var heard int64
		if agent != nil {
			var err error
			if heard, err = s.Heard(*agent); err != nil {
				return err
			}
		}
		open = append(open, what)
		about += fmt.Sprintf(" %s after %d", what, heard)
		return nil
	}
	unfinished, err := s.Unfinished()
	if err != nil {
		return err
	}
	for _, a := range unfinished {
		free, err := idle(s, dir, a)
		if err != nil {
			return err
		}
		inLine, err := s.InLine(a.Attempt)
		if err != nil {
			return err
		}
		if landing := a.Receipt != nil && a.Observation == nil; !landing && !inLine && !free {
			continue
		}
		var worker *project.Session
		if a.Target != nil {
			worker = &a.Target.Session
			begun, err := runs(dir).Background(a.Target.Root, a.Number)
			if err != nil {
				return err
			}
			// Nobody looks, so only a check that is followed is work under way. Its
			// end continues production.
			if a.Receipt == nil && slices.ContainsFunc(begun, func(b development.Begun) bool { return b.Followed }) {
				continue
			}
		}
		if err = add("ticket "+name(a.Attempt), worker); err != nil {
			return err
		}
	}
	owed, err := s.Owed()
	if err != nil {
		return err
	}
	for _, o := range owed {
		free, err := idleRole(s, dir, o)
		if err != nil {
			return err
		}
		if !free {
			continue
		}
		if err = add(duty(o), o.Session); err != nil {
			return err
		}
	}
	if len(open) == 0 {
		return nil
	}
	_, err = tell(p, s, p.Manager, about, unattended(open, p.Workspace))
	return err
}
