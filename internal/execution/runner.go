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
}

type Run struct {
	Assignment work.Assignment
	Workspace  development.Workspace
	Outcome    sessions.Outcome
	Receipt    *work.Receipt
	Evidence   string
	Issue      string `json:",omitempty"`
}

func lockTicket(dir, ticket string) (*os.File, error) {
	name := fmt.Sprintf("ticket-%x.lock", sha256.Sum256([]byte(ticket)))
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, work.ErrOwned
		}
		return nil, err
	}
	return f, nil
}

func (r Runner) Start(ticket, revision, base, effort string) (Run, error) {
	var run Run
	dir, err := r.Project.Operations()
	if err != nil {
		return run, err
	}
	lock, err := lockTicket(dir, ticket)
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
	run.Assignment, err = s.Take(ticket, revision)
	if err != nil {
		return run, err
	}
	run.Evidence, err = os.MkdirTemp(dir, "execution-")
	if err != nil {
		return run, err
	}
	run.Workspace, err = development.Checkout(r.Project, ticket, base)
	if err == nil {
		err = r.launch(s, &run, effort)
	}
	// A failed process or a lost result must not discard a committed receipt.
	var lookup error
	run.Receipt, lookup = s.Receipt(run.Assignment.Attempt)
	if err == nil && lookup == nil {
		if run.Receipt == nil {
			err = errors.New("no submission: review blocker or follow up with original session")
		} else if !sessions.SignedOut(run.Outcome, run.Receipt) {
			err = errors.New("submitted, but missing receipt sign-out; follow up with original session")
		}
	}
	err = errors.Join(err, lookup)
	if err != nil {
		run.Issue = err.Error()
	}
	return run, errors.Join(err, run.save())
}

func (run Run) save() error {
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(run.Evidence, "result.json"), data, 0600)
}

func (r Runner) launch(s *work.Store, run *Run, effort string) error {
	a, w := run.Assignment, run.Workspace
	role := Implementer()
	order, err := json.MarshalIndent(a.Order, "", "  ")
	if err != nil {
		return err
	}
	task := role.Instruction + "\n\n" + string(order)
	if err = os.WriteFile(filepath.Join(run.Evidence, "order.txt"), []byte(task), 0600); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(run.Evidence, "stderr.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	h := sessions.Headless{
		Binary: filepath.Join(r.Bin, "gui2-freehand"), Home: r.Home, Directory: w.Root,
		Model: role.Model, Effort: effort,
		Env: []string{
			"HOME=" + os.Getenv("HOME"), "USER=local", "LOGNAME=local", "TZ=Europe/Helsinki",
			"PATH=" + r.Bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"GUI2_PROJECT=" + r.Project.Workspace, "GUI2_TICKET=" + a.Ticket,
			"GUI2_ATTEMPT=" + strconv.Itoa(a.Number), "GUI2_GO_SDK=" + r.SDK, "GUI2_GO_MODULES=" + r.Modules,
		},
	}
	if err = s.MayRun(a.Attempt); err != nil {
		return err
	}
	run.Outcome, err = h.Start(task, log, func(ref project.Session) error {
		return s.Attach(work.Target{Attempt: a.Attempt, Root: w.Root, Base: w.Base, Session: ref})
	})
	return err
}
