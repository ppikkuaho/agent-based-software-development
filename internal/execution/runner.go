package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Runner starts a supplied eligible order, not a discovery loop. A lock
// protects the process; dropping it never clears a durable Work assignment.
type Runner struct {
	Project                 project.Project
	Bin, Home, SDK, Modules string
	Authority, QueueState   string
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

func (r Runner) Start(ticket, revision, base, effort string) (Run, error) {
	return r.run(ticket, revision, base, effort, nil)
}

type followUp struct {
	waitKey  string
	actor    project.Session
	previous work.Attempt
	cause    string
}

// Correct is a direct return to the same ticket, not a fresh assignment.
func (r Runner) Correct(actor project.Session, failed work.Attempt, cause, effort string) (Run, error) {
	return r.run(failed.Ticket, "", "", effort, &followUp{actor: actor, previous: failed, cause: cause})
}

// RecoverWait is an explicit manager action after checking the interrupted
// worker. It cannot issue a reply already reserved for delivery.
func (r Runner) RecoverWait(manager project.Session, ref work.QuestionRef, effort string) (Run, error) {
	if ref.Key == "" {
		return Run{}, work.ErrAttempt
	}
	return r.run(ref.Ticket, "", "", effort, &followUp{actor: manager, previous: ref.Attempt, waitKey: ref.Key})
}

func (r Runner) run(ticket, revision, base, effort string, next *followUp) (Run, error) {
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
	if effort == "" || !filepath.IsAbs(r.Home) {
		return run, errors.New("explicit effort and Freehand home required")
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
	defer s.Close()
	var prior *work.Landing
	var retained *project.Session
	if next == nil {
		run.Assignment, err = s.Take(ticket, revision)
	} else if next.waitKey != "" {
		var t work.Target
		run.Assignment, t, err = s.RecoverWait(next.actor, work.QuestionRef{Attempt: next.previous, Key: next.waitKey})
		if err != nil {
			return run, err
		}
		if e := canRecall(dir, t, ""); e != nil {
			return run, e
		}
		run.Workspace = development.Workspace{Root: t.Root, Base: t.Base}
		retained = &t.Session
	} else {
		l, e := s.Landing(next.previous)
		if e != nil {
			return run, e
		}
		var t work.Target
		run.Assignment, t, e = s.CorrectionInput(next.actor, next.previous)
		if e != nil {
			return run, e
		}
		if e = canRecall(dir, t, l.Revision); e != nil {
			return run, e
		}
		run.Workspace = development.Workspace{Root: t.Root, Base: t.Base}
		l.Cause = next.cause
		prior, retained = &l, &t.Session
	}
	if err != nil {
		return run, err
	}
	run.Evidence, err = os.MkdirTemp(dir, "execution-")
	if err != nil {
		if next == nil {
			run.NotStarted = true
			err = errors.Join(err, s.WorkerNotStarted(run.Assignment))
		}
		return run, err
	}
	if retained == nil {
		run.Workspace, err = development.Checkout(r.Project, ticket, base)
	}
	if err == nil {
		err = r.launch(s, &run, effort, prior, retained, next)
	}
	// A setup error or synchronous exec failure is conclusive only in this
	// call, while holding the ticket lock. A lost session event is not.
	if err != nil && !run.Outcome.ProcessStarted && (next == nil || next.waitKey == "") {
		run.NotStarted = true
		if next == nil && run.Workspace.Root != "" {
			err = errors.Join(err, run.Workspace.DiscardUnused())
		}
		if run.Assignment.Started != "" {
			err = errors.Join(err, s.WorkerNotStarted(run.Assignment))
		}
		run.Issue = err.Error()
		return run, errors.Join(err, run.save())
	}
	// A failed process or a lost result must not discard a committed receipt.
	var lookup error
	run.Receipt, lookup = s.Receipt(run.Assignment.Attempt)
	if err == nil && lookup == nil {
		if run.Receipt == nil {
			err = errors.New("no submission: review blocker or follow up with original session")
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
			"GUI2_PROJECT=" + r.Project.Workspace,
		},
	}
}

func (r Runner) launch(s *work.Store, run *Run, effort string, prior *work.Landing, retained *project.Session, next *followUp) error {
	a, w := run.Assignment, run.Workspace
	role := Implementer()
	log, err := os.Create(filepath.Join(run.Evidence, "stderr.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	h := r.headless(role, effort, w.Root)
	h.Resume = retained
	h.Env = append(h.Env, "GUI2_TICKET="+a.Ticket,
		"GUI2_ATTEMPT="+strconv.Itoa(a.Number), "GUI2_GO_SDK="+r.SDK, "GUI2_GO_MODULES="+r.Modules)
	attach := func(ref project.Session) error {
		return s.Attach(work.Target{Attempt: a.Attempt, Root: w.Root, Base: w.Base, Session: ref})
	}
	if retained != nil && prior == nil {
		return r.continueWaiting(s, run, h, log, attach, *retained)
	}
	input := struct {
		work.Order
		Attempt int
		Prior   *work.Landing `json:",omitempty"`
	}{a.Order, a.Number, prior}
	order, err := json.MarshalIndent(input, "", "  ")
	if err != nil {
		return err
	}
	task := role.Instruction + "\n\n" + string(order)
	if err = os.WriteFile(filepath.Join(run.Evidence, "order.txt"), []byte(task), 0600); err != nil {
		return err
	}
	run.Outcome, err = h.Start(task, log, func() error {
		if prior == nil {
			return s.MayRun(a.Attempt)
		}
		// The target, order and history have been checked. Make the actual
		// correction claim only at the process creation boundary.
		assigned, _, e := s.Correct(next.actor, prior.Attempt, prior.Cause)
		if e == nil {
			run.Assignment = assigned
		}
		return e
	}, attach)
	if err != nil {
		return err
	}
	if run.Outcome.Status != "done" && run.Outcome.Status != "replied" {
		return errors.New("uncertain worker exit; investigate original session")
	}
	return r.continueWaiting(s, run, h, log, attach, run.Outcome.Session)
}
