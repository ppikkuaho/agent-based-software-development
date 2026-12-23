package execution

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Runner starts agents. A lock protects the process; dropping it never clears
// a durable Work assignment.
type Runner struct {
	Project project.Project
	Bin     string
	Settings
}

type Run struct {
	NotStarted bool `json:",omitempty"`
	Assignment work.Assignment
	Workspace  development.Workspace
	Outcome    sessions.Outcome
	Receipt    *work.Receipt
	Evidence   string
	Issue      string `json:",omitempty"`
}

func lockPath(dir, ticket string) string {
	return filepath.Join(dir, fmt.Sprintf("ticket-%x.lock", sha256.Sum256([]byte(ticket))))
}

func lockJob(path string, occupied error) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, occupied
		}
		return nil, err
	}
	return f, nil
}

// Start claims the order before it asks for the base. What the claim waited for
// is on main by then, so the checkout has it.
func (r Runner) Start(ticket, revision string, base func() (string, error)) (Run, error) {
	var run Run
	dir, err := r.Project.Operations()
	if err != nil {
		return run, err
	}
	lock, err := lockJob(lockPath(dir, ticket), work.ErrOwned)
	if err != nil {
		return run, err
	}
	defer lock.Close()
	if !filepath.IsAbs(r.Home) {
		return run, errors.New("absolute Freehand home required")
	}
	r.Home, err = filepath.EvalSymlinks(r.Home)
	if err != nil {
		return run, err
	}
	for _, p := range []string{filepath.Join(r.Bin, "gui2-freehand"), filepath.Join(r.Bin, "dev"), r.SDK, r.Modules} {
		info, e := os.Stat(p)
		if e != nil {
			return run, e
		}
		if !filepath.IsAbs(p) || !info.Mode().IsRegular() {
			return run, fmt.Errorf("invalid runner input %s", p)
		}
	}
	s, err := work.Open(r.Project)
	if err != nil {
		return run, err
	}
	defer func() {
		lock.Close()
		lookAgain(r.Project, s, run.Outcome.Session)
		s.Close()
	}()
	if run.Assignment, err = s.Take(ticket, revision); err != nil {
		return run, err
	}
	if run.Evidence, err = os.MkdirTemp(dir, "execution-"); err != nil {
		run.NotStarted = true
		return run, errors.Join(err, s.WorkerNotStarted(run.Assignment))
	}
	var tip string
	if tip, err = base(); err == nil {
		run.Workspace, err = development.Checkout(r.Project, ticket, tip)
	}
	if err == nil {
		err = r.launch(s, &run)
	}
	// A setup error or synchronous exec failure is conclusive only in this
	// call, while holding the ticket lock. A lost session event is not.
	if err != nil && !run.Outcome.ProcessStarted {
		run.NotStarted = true
		if run.Workspace.Root != "" {
			err = errors.Join(err, run.Workspace.DiscardUnused())
		}
		err = errors.Join(err, s.WorkerNotStarted(run.Assignment))
		run.Issue = err.Error()
		return run, errors.Join(err, run.save())
	}
	// A failed process or a lost result must not discard a committed receipt.
	var lookup error
	run.Receipt, lookup = s.Receipt(run.Assignment.Attempt)
	if err == nil && lookup == nil {
		if run.Receipt == nil {
			// A worker that waits has stopped in order. The answer gives the
			// same session another turn; nobody has to stay for that.
			if message, e := s.Waiting(run.Assignment.Attempt); e != nil || message == 0 {
				err = errors.Join(e, errors.New("no submission: review blocker or follow up with original session"))
			}
		} else if !sessions.ReferencesCheck(run.Outcome, run.Receipt.Revision, run.Receipt.Run) {
			err = errors.New("submitted, but could not confirm the checked revision in the final reply; follow up with original session")
		}
	}
	err = errors.Join(err, lookup)
	if err != nil {
		run.Issue = err.Error()
	}
	return run, errors.Join(err, run.save())
}

func (run Run) save() error { return saveJSON(run.Evidence, "result.json", run) }

func saveJSON(dir, name string, result any) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), data, 0600)
}

func (r Runner) headless(role sessions.Role, effort, root string) sessions.Headless {
	return sessions.Headless{
		Binary: filepath.Join(r.Bin, "gui2-freehand"), Home: r.Home, Directory: root,
		Model: role.Model, Effort: effort,
		Env: []string{
			"HOME=" + os.Getenv("HOME"), "USER=local", "LOGNAME=local", "TZ=Europe/Helsinki",
			"PATH=" + r.Bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"GUI2_PROJECT=" + r.Project.Workspace, "GUI2_BRIDGE=" + filepath.Join(r.Bin, "gui2"),
		},
	}
}

func (r Runner) launch(s *work.Store, run *Run) error {
	a, w := run.Assignment, run.Workspace
	role := r.Implementer()
	log, err := os.Create(filepath.Join(run.Evidence, "stderr.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	h := r.headless(role, cmp.Or(a.Order.Effort, role.Effort), w.Root)
	h.Env = append(h.Env, "GUI2_GO_SDK="+r.SDK, "GUI2_GO_MODULES="+r.Modules)
	dir := filepath.Dir(run.Evidence)
	order, err := json.MarshalIndent(a.Order, "", "  ")
	if err != nil {
		return err
	}
	task := role.Instruction + "\n\n" + string(order)
	if err = os.WriteFile(filepath.Join(run.Evidence, "order.txt"), []byte(task), 0600); err != nil {
		return err
	}
	run.Outcome, err = h.Start(task, log, func() error { return s.MayRun(a.Attempt) }, func(ref project.Session) error {
		h.Resume = &ref
		return errors.Join(s.Attach(work.Target{Attempt: a.Attempt, Root: w.Root, Base: w.Base, Session: ref}), remember(dir, lockPath(dir, a.Ticket), h, ref))
	})
	if err != nil {
		return err
	}
	if run.Outcome.Status != "done" && run.Outcome.Status != "replied" {
		return errors.New("uncertain worker exit; investigate original session")
	}
	return nil
}
