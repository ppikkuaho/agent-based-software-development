package execution

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

const (
	// The owner asked for a check about once a minute that every open
	// assignment is being worked on (D68; 2026-12-23).
	regular = time.Minute
	// How soon a recorded change or the end of a landing is noticed. This is
	// the queue client's own cadence (landing/submit.py:137).
	cadence = 2 * time.Second
)

// Settings are the project's production paths. They are recorded once when
// production begins, so that any agent's command can set off the next step, in
// the same environment and not in that agent's own.
type Settings struct{ Home, SDK, Modules, Authority, QueueState, Path string }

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
	data, err := os.ReadFile(name)
	if err != nil {
		return set, err
	}
	return set, json.Unmarshal(data, &set)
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
// assignment is open or a landing is under way. Each ticket runs in a process
// of its own, so nothing here ends a worker.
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
	w := &watcher{Runner: r, dir: dir, s: s, land: land, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan string)}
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
	running, tried map[string]bool // orders this process has started
	ended          chan string
	checked        time.Time // the last regular check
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
			err = notifyAll(w.Project, w.s)
		}
		open, landing, problem := w.look()
		err = errors.Join(err, problem)
		if err != nil {
			fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), err)
		}
		if !open && !landing && len(w.running) == 0 {
			return seen, nil
		}
		for n := seen; n == seen; {
			select {
			case ticket := <-w.ended:
				// Whatever it left is in the store. If it never started, only
				// the regular check tries it again.
				delete(w.running, ticket)
				w.tried[ticket] = true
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
		}
	}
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
	for _, a := range unfinished {
		switch {
		case a.Receipt == nil:
			open = true
			err = w.attend(a)
		case a.Observation != nil:
			err = w.tellCoordinator("refused "+name(a.Attempt), notMerged(a.Attempt, a.Observation.Failure, evidence(w.dir, *a.Observation)))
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
			if errors.Is(err, work.ErrPaused) {
				continue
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
	ready, err := w.s.Ready(w.tried)
	problem = errors.Join(problem, err)
	for _, order := range ready {
		if w.running[order.Ticket] {
			continue
		}
		cmd, err := detach(w.Project, "ticket", w.Project.Workspace, order.Ticket)
		if err != nil {
			problem = errors.Join(problem, err)
			continue
		}
		w.running[order.Ticket] = true
		go func() {
			_ = cmd.Wait()
			w.ended <- order.Ticket
		}()
	}
	return open, landing, problem
}

func name(a work.Attempt) string { return fmt.Sprintf("%s/%d", a.Ticket, a.Number) }

// idle says that no process holds an assignment, and that it is still open and
// not waiting. Its worker stopped, or it and its runner died. Ask Work after the
// lock: a runner lets go only when what its worker did is recorded.
func idle(s *work.Store, dir string, a work.Outstanding) (bool, error) {
	live, err := ownerLive(lockPath(dir, a.Ticket))
	if live || err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	err = s.MayRun(a.Attempt)
	if work.Refused(err) || errors.Is(err, work.ErrAttempt) || errors.Is(err, work.ErrWaiting) {
		return false, nil
	}
	return err == nil, err
}

// attend reminds a worker that stopped once. If it stops again, or cannot be
// reached, the coordinator decides. New help from an agent earns one new
// reminder. A notice never does.
func (w *watcher) attend(a work.Outstanding) error {
	if free, err := idle(w.s, w.dir, a); !free || err != nil {
		return err
	}
	if a.Target == nil {
		return w.tellCoordinator("unreachable "+name(a.Attempt), unreachable(a.Attempt, "its start did not confirm a session"))
	}
	worker := a.Target.Session
	heard, err := w.s.Heard(worker)
	if err != nil {
		return err
	}
	about := fmt.Sprintf("%s after %d", name(a.Attempt), heard)
	held, err := w.s.Pending(worker)
	if err != nil {
		return err
	}
	if len(held) != 0 {
		if held[0].Problem == "" {
			return nil // It is about to take this.
		}
		return w.tellCoordinator("unreachable "+about, unreachable(a.Attempt, held[0].Problem)+" "+transcript(worker))
	}
	if a.Number > 1 {
		if told, err := Return(w.Project, w.s, a.Attempt, worker); told || err != nil {
			return err
		}
	}
	if told, err := tell(w.Project, w.s, worker, "stopped "+about, reminder(a.Attempt)); told || err != nil {
		return err
	}
	return w.tellCoordinator("stopped "+about, stoppedAgain(a.Attempt, worker))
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

func (r Runner) tellCoordinator(s *work.Store, about, text string) error {
	to, err := s.Coordinator()
	if err == nil {
		_, err = tell(r.Project, s, to, about, text)
	}
	return err
}

func (w *watcher) tellCoordinator(about, text string) error {
	return w.Runner.tellCoordinator(w.s, about, text)
}

// Ticket runs one ready order from its claim to the end of its worker's turn.
// A lost race is no news. A start that failed is, and sets off nothing more.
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
		if !work.Refused(err) {
			err = errors.Join(err, r.tellCoordinator(s, "unstarted "+ticket+" "+revision, notStarted(ticket, err)))
		}
		return err
	}
	Continue(r.Project)
	return err
}

// Unattended tells a returning manager which tickets nobody is working on or
// landing, when nobody is looking either. It starts nothing: opening a terminal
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
	unfinished, err := s.Unfinished()
	if err != nil {
		return err
	}
	var open []string
	about := "unattended"
	for _, a := range unfinished {
		free, err := idle(s, dir, a)
		if err != nil {
			return err
		}
		if landing := a.Receipt != nil && a.Observation == nil; !landing && !free {
			continue
		}
		open = append(open, name(a.Attempt))
		about += " " + name(a.Attempt)
		if a.Target != nil {
			heard, err := s.Heard(a.Target.Session)
			if err != nil {
				return err
			}
			about += fmt.Sprintf(" after %d", heard)
		}
	}
	if len(open) == 0 {
		return nil
	}
	_, err = tell(p, s, p.Manager, about, unattended(open))
	return err
}
