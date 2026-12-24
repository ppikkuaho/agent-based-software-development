package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	// assignment is being worked on (2026-12-23).
	regular = time.Minute
	// How soon a recorded change is noticed.
	cadence = 2 * time.Second
)

// Settings are the project's production paths and what can be tuned while it
// runs. They are recorded once when production begins, so that any agent's
// command can set off the next step, in the same environment and not in that
// agent's own. The file can be edited; the next start reads it.
type Settings struct {
	Home, SDK, Modules, Authority, Path string

	Roles map[string]RoleSetting `json:",omitempty"`
	// Where the pool keeps a worker for checks, one for each entry: "any", or a
	// machine by the name that the pool has for it. Merging takes them over into
	// the list of all projects if there is none yet; after that only that counts.
	Workers []string `json:",omitempty"`
}

// Merger is what puts commits on main with these settings.
func (set Settings) Merger(p project.Project) (merging.Merger, error) {
	m, err := merging.New(p, set.Authority, set.Modules, set.SDK, set.Path, set.Workers)
	m.Replaced, m.HandOver = replaced, func() error { return Merge(p) }
	return m, err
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
	for role, r := range set.Roles {
		if r.Cache != "" && r.Cache != "5m" && r.Cache != "1h" {
			return set, fmt.Errorf("%s: Cache of %s is %q; it can be \"5m\" or \"1h\"", name, role, r.Cache)
		}
		if r.CompactAt != 0 && r.CompactAt < leastCompactAt {
			return set, fmt.Errorf("%s: CompactAt of %s is %d; it has to be at least %d, because a compaction can leave more than half of that", name, role, r.CompactAt, leastCompactAt)
		}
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
	set.Roles = standard()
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

// replaced says that a process started now would be of another build. If that
// cannot be told, starting one fails too, and gives the reason.
func replaced() bool {
	own, err := sessions.OwnFolder()
	if err != nil {
		return true
	}
	folder, err := sessions.StartFolder(own)
	return err != nil || folder != own
}

// detach starts another gui2 command that outlives this one, from the build that
// is in use now.
func detach(p project.Project, args ...string) (*exec.Cmd, error) {
	own, err := sessions.OwnFolder()
	if err != nil {
		return nil, err
	}
	folder, err := sessions.StartFolder(own)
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
	cmd := exec.Command(filepath.Join(folder, "gui2"), args...)
	cmd.Dir, cmd.Stderr = p.Workspace, log
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + path}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

var errLooking = errors.New("another process is looking")

// Watch is the one process that looks at a project. It stays while an
// assignment is open, a change is in line, a message is not taken yet or main
// has a version that a long test still has to judge.
// Each ticket runs in a process of its own, so nothing here ends a worker.
func (r Runner) Watch() error {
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
	w := &watcher{Runner: r, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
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
		if replaced() { // After the lock, or the new one would end at once.
			_, err = detach(r.Project, "watch", r.Project.Workspace)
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
	running, tried map[string]bool // what this process has started
	ended          chan ended
	again          bool      // what ended in order may have been refused and still be due
	checked        time.Time // the last regular check
	still          int64     // what was recorded when everything first stood still, or 0
	since          time.Time // when that was
}

type ended struct {
	key    string
	failed bool
}

func (w *watcher) run(commits func() (int64, error)) (seen int64, err error) {
	asked := false // for workers, since the last regular check
	for {
		if seen, err = commits(); err != nil {
			return seen, err
		}
		if time.Since(w.checked) >= regular {
			// Try again what failed, in case its reason is gone.
			w.checked = time.Now()
			if w.still == 0 { // Else the second look has to find the same.
				clear(w.tried)
			}
			w.again, asked = false, false
			// A message that finds its conversation locked by tidy goes right after.
			err = errors.Join(w.tidy(), w.resumeCut(), notifyAll(w.Project, w.s))
			// Main may pass by now, a pause may be over, or a merge was killed.
			due, problem := merging.Waiting(w.s, w.dir)
			if due && problem == nil {
				problem = Merge(w.Project)
			}
			err = errors.Join(err, problem)
		}
		open, problem := w.look()
		held, unread := w.s.PendingRecipients()
		inLine, unasked := w.s.MergeDue()
		untested, unknown := w.long()
		err = errors.Join(err, problem, unread, unasked, unknown)
		if (open || inLine) && !asked { // A long test needs no worker.
			asked = true
			err = errors.Join(err, w.startWorkers())
		}
		waits, quiet := false, !inLine && !untested && !w.again && len(w.running) == 0
		if quiet && err == nil {
			waits, err = w.standing(seen, held)
		} else {
			w.still = 0
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), err)
		}
		if quiet && !waits && !open && len(held) == 0 {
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
			if replaced() {
				return seen, nil
			}
			if time.Since(w.checked) >= regular {
				break
			}
			if n, err = commits(); err != nil {
				return seen, err
			}
		}
	}
}

// standing tells the next who has to hear it that everything stands still, or
// is finished, if that was so a minute ago too and nothing was recorded since. It
// says whether somebody is still to hear it.
func (w *watcher) standing(seen int64, held []work.Message) (waits bool, err error) {
	first := w.still
	w.still = 0
	paused, err := w.s.Paused()
	if err != nil || paused || slices.ContainsFunc(held, func(m work.Message) bool { return arrives(w.Project, m) }) {
		return false, err
	}
	if busy, err := w.anybody(); busy || err != nil {
		return false, err
	}
	due, err := w.standstill()
	for _, n := range due {
		if told, err := w.s.Told(n.to, n.about); err != nil {
			return false, err
		} else if told {
			continue
		}
		if first != seen {
			w.since = time.Now()
		} else if time.Since(w.since) >= regular {
			text, _ := n.text()
			_, err = tell(w.Project, w.s, n.to, n.about, text)
			return true, err
		}
		w.still = seen
		return true, nil
	}
	return false, err
}

// standstill is what is heard one after the other when nobody works: what is
// open by the coordinator and then the manager, or by the manager that all is done.
func (w *watcher) standstill() ([]notice, error) {
	open, err := w.s.Open()
	if err != nil {
		return nil, err
	}
	if len(open) == 0 {
		assignment, closed, err := w.s.Finished()
		if closed == 0 || err != nil {
			return nil, err
		}
		return []notice{{w.Project.Manager, fmt.Sprintf("finished %s %d", assignment, closed), plain(everythingFinished)}}, nil
	}
	to, err := w.coordinator(w.s)
	about := fmt.Sprintf("open %x", sha256.Sum256(fmt.Append(nil, open)))
	return []notice{{to, about, plain(standsStill(open, w.Project.Workspace, false))},
		{w.Project.Manager, about, plain(standsStill(open, w.Project.Workspace, true))}}, err
}

// anybody says whether an agent is at work, also one whose work is done. The
// manager does not count: its window can stay open without a turn.
func (w *watcher) anybody() (busy bool, err error) {
	peers, err := w.s.Peers(w.Project.Manager, true)
	for _, p := range peers {
		c, unread := recalled(recallPath(w.dir, p.Session))
		if errors.Is(unread, os.ErrNotExist) {
			continue
		}
		if err = unread; err == nil {
			busy, err = atWork(c.Lock, c.Resume)
		}
		if busy || err != nil {
			break
		}
	}
	return busy, err
}

// arrives says whether a waiting message can still be taken by itself. Only the
// user starts the manager, and nothing reaches a deleted session.
func arrives(p project.Project, m work.Message) bool {
	return m.Recipient() != p.Manager && !strings.HasPrefix(m.Problem, sessions.Gone)
}

// startWorkers reads the settings each time, so that an edit counts.
func (w *watcher) startWorkers() error {
	set, err := ReadSettings(w.Project)
	if err != nil {
		return err
	}
	m, err := set.Merger(w.Project)
	if err != nil {
		return err
	}
	return m.StartWorkers()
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
// decides nothing: it replaces no worker and judges no result.
func (w *watcher) look() (open bool, problem error) {
	paused, err := w.s.Paused()
	if err != nil {
		return false, err
	}
	unfinished, err := w.s.Unfinished()
	if err != nil {
		return false, err
	}
	if paused { // Only who still has a turn can use a worker.
		for _, a := range unfinished {
			live, err := ticketAtWork(w.dir, a)
			open, problem = open || live, errors.Join(problem, err)
		}
		return open, problem
	}
	problem = w.tellDue()
	for _, a := range unfinished {
		open = true
		problem = errors.Join(problem, w.attendTicket(a))
	}
	owed, err := w.s.Owed()
	problem = errors.Join(problem, err)
	for _, o := range owed {
		open = true
		problem = errors.Join(problem, w.attendRole(o))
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
	busy, err := held(initialLock(w.dir, work.Planner))
	ready, problems := w.s.Ready(w.tried)
	problem = errors.Join(problem, problems)
	if !busy && err == nil && problems == nil {
		problem = errors.Join(problem, w.replenish(ready))
	}
	for _, order := range ready.Ready {
		problem = errors.Join(problem, w.start("ticket", order.Ticket, order.Key()))
	}
	return open, problem
}

// start runs what is due in a process of its own, once until the next regular
// check. That process makes the claim.
func (w *watcher) start(kind, id, key string) error {
	if w.running[key] || w.tried[key] {
		return nil
	}
	args := []string{kind, w.Project.Workspace}
	if id != "" {
		args = append(args, id)
	}
	cmd, err := detach(w.Project, args...)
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
	d, err := w.s.Demand(ready)
	if d == nil || err != nil {
		return err
	}
	_, err = tell(w.Project, w.s, d.Planner, d.Fact, wanted(*d, w.Project.Workspace))
	return err
}

// notice is what somebody has to hear once. Only telling it needs the text, and
// that of a failed test needs the project's repository.
type notice struct {
	to    project.Session
	about string
	text  func() (string, error)
}

func plain(text string) func() (string, error) { return func() (string, error) { return text, nil } }

// notices is the one list of them, whether told already or not. A look tells
// them, and Untold asks whether one is new.
func (r Runner) notices(s *work.Store) (due []notice, problem error) {
	lost, err := s.Lost()
	problem = errors.Join(problem, err)
	for _, l := range lost {
		due = append(due, notice{l.Worker, "taken " + l.Ticket, plain(taken(l))})
	}
	made, said, err := r.copyMissing()
	problem = errors.Join(problem, err)
	if made != "" {
		due = append(due, notice{r.Project.Manager, "no copy since " + made, plain(noCopy(made, said))})
	}
	judged, err := s.Judgments()
	coordinator, unknown := r.coordinator(s)
	if problem = errors.Join(problem, err, unknown); unknown != nil {
		return due, problem
	}
	for _, j := range judged {
		to := coordinator
		if j.To == work.Manager {
			to = r.Project.Manager
		}
		due = append(due, notice{to, j.Fact, plain(judgment(j, r.Project.Workspace))})
	}
	failed, err := s.UntoldFailures()
	engineer, unknown := r.testEngineer(s)
	if problem = errors.Join(problem, err, unknown); unknown != nil {
		return due, problem
	}
	for _, t := range failed {
		due = append(due, notice{engineer, t.About(), func() (string, error) { return r.failure(s, t) }})
	}
	back, err := turnedBack(s)
	problem = errors.Join(problem, err)
	for _, b := range back {
		due = append(due, notice{engineer, b.About(), plain(wasTurnedBack(b))})
	}
	about, text, err := r.slow(r.Project, s)
	if about != "" {
		due = append(due, notice{engineer, about, plain(text)})
	}
	return due, errors.Join(problem, err)
}

// copyMissing reads what copy.sh wrote: the day of the last good copy, or of the
// first failure if there was none, if that was more than three days ago, and why
// the last attempt failed, if one is noted. It is empty while this Mac has been
// awake for less than an hour: macOS starts copy.sh every ten minutes, so a
// first run may still bring the copy.
func (r Runner) copyMissing() (made, said string, err error) {
	dir, err := r.Project.ExistingOperations()
	if err != nil {
		return "", "", err
	}
	text, err := os.ReadFile(filepath.Join(dir, "..", "..", "copy.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return "", "", nil // The copy is not installed.
	}
	good, failed, _ := strings.Cut(strings.TrimSpace(string(text)), "\n")
	made, _, _ = strings.Cut(strings.TrimPrefix(good, "last good copy: "), ",") // What it is without follows.
	made = strings.TrimPrefix(made, "none since ")
	if err != nil || made == "none" { // An older copy.sh wrote no day after "none".
		return "", "", err
	}
	day, err := time.ParseInLocation(time.DateOnly, made, time.Local)
	// The hour is not known, so the day itself does not count.
	if err != nil || time.Now().Before(day.AddDate(0, 0, 4)) || justAwake() {
		return "", "", err
	}
	_, said, _ = strings.Cut(failed, ": ") // after "failed DATE TIME"
	return made, said, nil
}

var second = regexp.MustCompile(`\{ sec = (\d+)`)

// justAwake says whether this Mac started or woke less than an hour ago. macOS
// gives 0 for a waking that has not been. Times that cannot be read hold nothing back.
func justAwake() bool {
	out, _ := exec.Command("sysctl", "-n", "kern.boottime", "kern.waketime").Output()
	return slices.ContainsFunc(second.FindAllStringSubmatch(string(out), -1), func(found []string) bool {
		at, err := strconv.ParseInt(found[1], 10, 64)
		return err == nil && time.Since(time.Unix(at, 0)) < time.Hour
	})
}

func (w *watcher) tellDue() error {
	due, problem := w.notices(w.s)
	for _, n := range due {
		text, err := n.text()
		if err == nil {
			_, err = tell(w.Project, w.s, n.to, n.about, text)
		}
		problem = errors.Join(problem, err)
	}
	return problem
}

// The names of what a look tells and somebody else asks for or tells too.
func aboutStop(name string, heard int64) string {
	return fmt.Sprintf("stopped %s after %d", name, heard)
}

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
		if arrives(p, m) {
			return true, nil
		}
	}
	set, unread := ReadSettings(p) // The page names settings that cannot be read.
	due, problem := Runner{Project: p, Settings: set}.notices(s)
	for _, n := range due {
		if told, err := s.Tell(n.to, n.about, ""); told || err != nil {
			return told, err
		}
	}
	starts, unassigned := s.Assign()
	owed, err := s.Owed()
	if len(starts)+len(owed) > 0 || unassigned != nil || err != nil {
		return len(starts)+len(owed) > 0, errors.Join(unassigned, err)
	}
	if problem != nil && unread == nil {
		return false, problem
	}
	ready, err := s.Ready(nil)
	if err != nil {
		return false, nil // As in a look: the page has the reason beside the order.
	}
	d, err := s.Demand(ready)
	if d == nil || err != nil {
		return false, err
	}
	return s.Tell(d.Planner, d.Fact, "")
}

func name(a work.Attempt) string { return fmt.Sprintf("%s/%d", a.Ticket, a.Number) }

// idle says that nobody is at work on a ticket and that Work knows no reason why
// it stands. Its worker stopped, or it and its runner died. Ask Work after the
// lock: a runner lets go only when what its worker did is recorded.
func idle(s *work.Store, dir string, a work.Outstanding) (bool, error) {
	live, err := ticketAtWork(dir, a)
	if live || err != nil {
		return false, err
	}
	return s.WithImplementer(a.Attempt)
}

// idleRole is the same for a role. A question it asked counts as waiting.
func idleRole(s *work.Store, dir string, o work.Owed) (bool, error) {
	live, err := atWork(initialLock(dir, o.Job), o.Session)
	if live || err != nil {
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
	if free, err := idle(w.s, w.dir, a); !free || err != nil {
		return err
	}
	return w.attend(name(a.Attempt), fmt.Sprintf("ticket %s (attempt %d)", a.Ticket, a.Number), workerOf(a), reminder(a.Attempt), a.Ticket, false)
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
	return w.attend(o.Job+" "+o.Decision, duty(o), o.Session, roleReminder(o, w.Project.Workspace), "", false)
}

// attend reminds an agent that stopped once. If it stops again, or cannot be
// reached, the coordinator decides, but not while Claude answers nobody. New help from an agent earns one new
// reminder, and so does a hold of the ticket's design. A notice never does. A
// turn that was cut off is treated the same, with another text.
// Its callers have asked whether the agent is at work.
func (w *watcher) attend(name, what string, agent *project.Session, text, ticket string, cut bool) error {
	tickets, err := w.s.Tickets()
	if err != nil {
		return err
	}
	wayOut := ""
	if slices.ContainsFunc(tickets, func(t work.TicketProgress) bool {
		return t.Ticket == ticket || agent != nil && t.Target != nil && t.Target.Session == *agent
	}) {
		wayOut = reassign(w.Project.Workspace)
	}
	if agent == nil {
		return w.tellCoordinator("unreachable "+name, unreachable(what, "its start did not confirm a session")+wayOut)
	}
	if now, err := sessions.WasCutOff(*agent); now != cut || err != nil {
		return err // The regular look sees to a turn that was cut off.
	}
	heard, err := w.s.Heard(*agent)
	if err != nil {
		return err
	}
	about, err := w.s.Anew(aboutStop(name, heard), ticket)
	if err != nil {
		return err
	}
	held, err := w.s.Pending(*agent)
	if err != nil {
		return err
	}
	// Other input does not say that a turn was cut off.
	if len(held) == 0 || cut {
		if told, err := tell(w.Project, w.s, *agent, about, text); told || err != nil {
			return err
		}
	}
	to, err := w.coordinator(w.s)
	if err != nil {
		return err
	}
	if to == *agent { // It cannot decide about itself.
		to = w.Project.Manager
	}
	words := stoppedAgain(what, *agent)
	if len(held) != 0 {
		if held[0].Problem == "" || strings.HasPrefix(held[0].Problem, sessions.Unanswered) {
			return nil // It is about to take this, or does so when Claude answers again.
		}
		about, words = fmt.Sprintf("unreachable %s after %d", name, heard), unreachable(what, held[0].Problem)+" "+transcript(*agent)
	}
	_, err = tell(w.Project, w.s, to, about, words+wayOut)
	return err
}

// resumeCut lets every conversation without a window go on whose turn was cut
// off, whatever it was about, except on a ticket that was taken from it.
func (w *watcher) resumeCut() error {
	lost, err := w.s.Lost()
	if err != nil {
		return err
	}
	peers, problem := w.s.Peers(w.Project.Manager, true)
	for _, p := range slices.Backward(peers) { // The last attempt names the work.
		c, err := recalled(recallPath(w.dir, p.Session))
		if errors.Is(err, os.ErrNotExist) || isLost(lost, p.Session) {
			continue
		}
		busy, cut := false, false
		if err == nil {
			busy, err = held(c.Lock)
		}
		if err == nil && !busy {
			cut, err = sessions.WasCutOff(*c.Resume)
		}
		if cut {
			// If this fails, so does the turn, and that is told.
			activity, _ := sessions.Inspect(*c.Resume, c.Directory)
			err = w.attend("turn "+p.Session, "the work of "+p.Role, c.Resume, cutOff(activity.CutOff), "", true)
		}
		problem = errors.Join(problem, err)
	}
	return problem
}

// tellCut says the same under the same name before a turn that another message
// sets off. After that turn nothing shows any more that the last was cut off.
func tellCut(s *work.Store, agent project.Session, files []string) error {
	cut, err := sessions.WasCutOff(agent)
	if !cut || err != nil {
		return err
	}
	lost, err := s.Lost()
	if err != nil || isLost(lost, agent.ID) {
		return err
	}
	heard, err := s.Heard(agent)
	if err == nil {
		_, err = s.Tell(agent, aboutStop("turn "+agent.ID, heard), cutOff(files))
	}
	return err
}

func isLost(lost []work.Lost, session string) bool {
	return slices.ContainsFunc(lost, func(l work.Lost) bool { return l.Worker.ID == session })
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

// coordinator is the manager as long as there is no coordinator.
func (r Runner) coordinator(s *work.Store) (project.Session, error) {
	to, err := s.Coordinator()
	if to == nil {
		to = &r.Project.Manager
	}
	return *to, err
}

func (r Runner) tellCoordinator(s *work.Store, about, text string) error {
	to, err := r.coordinator(s)
	if err == nil {
		_, err = tell(r.Project, s, to, about, text)
	}
	return err
}

func (w *watcher) tellCoordinator(about, text string) error {
	return w.Runner.tellCoordinator(w.s, about, text)
}

// Ticket runs one ready order from its claim to the end of its worker's turn.
// A refused claim is no news and no failure: the watcher tries again what is
// still due. A start that failed is news, and sets off nothing more.
func (r Runner) Ticket(ticket string) error {
	s, err := work.Open(r.Project)
	if err != nil {
		return err
	}
	defer s.Close()
	revision, err := s.ProductionOrder(ticket)
	if err != nil {
		return err
	}
	run, err := r.Start(ticket, revision, r.Main.Base)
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
	tickets, err := s.Tickets()
	if err != nil {
		return err
	}
	for _, a := range tickets {
		free, err := idle(s, dir, work.Outstanding{Attempt: a.Attempt, Target: a.Target})
		if err != nil {
			return err
		}
		if a.State != work.Submitted && !free { // Nobody merges what is submitted.
			continue
		}
		var worker *project.Session
		if a.Target != nil {
			worker = &a.Target.Session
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
