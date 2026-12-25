package execution

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Runner starts agents. A lock protects the process; dropping it never clears
// a durable Work assignment.
type Runner struct {
	Project project.Project
	Bin     string
	Main    merging.Merger // answers for the versions on main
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

// place names one implementer's work on a ticket. The first has the ticket's
// own name. A ticket that was taken from it gets another worktree and lock.
func place(dir string, a work.Attempt) string {
	if a.Number > 1 {
		return development.TicketRoot(dir, name(a))
	}
	return development.TicketRoot(dir, a.Ticket)
}

// rootOf is the same for work that is under way. A ticket that an earlier build
// returned to its implementer has kept it.
func rootOf(dir string, a work.Outstanding) string {
	if a.Target != nil {
		return a.Target.Root
	}
	return place(dir, a.Attempt)
}

func lockPath(dir, root string) string {
	return filepath.Join(dir, "ticket-"+filepath.Base(root)+".lock")
}

func lockJob(path string, occupied error) (*os.File, error) {
	f, err := project.Lock(path)
	if err == nil && f == nil {
		err = occupied
	}
	return f, err
}

// Start claims the order before it asks for the base. What the claim waited for
// is on main by then, so the checkout has it.
func (r Runner) Start(ticket, revision string, base func() (string, error)) (Run, error) {
	var run Run
	dir, err := r.Project.Operations()
	if err != nil {
		return run, err
	}
	if !filepath.IsAbs(r.Home) {
		return run, errors.New("absolute Freehand home required")
	}
	r.Home, err = filepath.EvalSymlinks(r.Home)
	if err != nil {
		return run, err
	}
	needed := []string{filepath.Join(r.Bin, "gui2-freehand"), filepath.Join(r.Bin, "dev")}
	if r.SDK != "" {
		needed = append(needed, r.SDK, r.Modules)
	}
	for _, p := range needed {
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
	before, err := s.Attempts(ticket)
	if err != nil {
		return run, errors.Join(err, s.Close())
	}
	root := place(dir, work.Attempt{Ticket: ticket, Number: before + 1})
	lock, err := lockJob(lockPath(dir, root), work.ErrOwned)
	if err != nil {
		return run, errors.Join(err, s.Close())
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
		run.Workspace, err = r.checkout(dir, root, tip, run.Assignment.Earlier)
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

// headless is a conversation in root with the programs of this build.
func (r Runner) headless(role sessions.Role, root, lock string) sessions.Headless {
	dir := filepath.Dir(lock) // that of the project's records
	env := append(merging.GoEnv(dir), role.Env()...)
	switch role.Name { // They have one job, and their first message is all of it. The others need today's instruction.
	case "implementer", "designer", "delegate", "qa", "code":
		env = append(env, "GUI2_FIRST_STAYS=1") // for Freehand, whose compaction leaves that message as it is
	}
	return sessions.Headless{
		Binary: filepath.Join(r.Bin, "gui2-freehand"), Home: r.Home, Directory: root,
		Model: role.Model, Effort: role.Effort,
		Env: append(env,
			"HOME="+os.Getenv("HOME"), "USER=local", "LOGNAME=local",
			"PATH="+r.Bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"GUI2_PROJECT="+r.Project.Workspace, "GUI2_BRIDGE="+filepath.Join(r.Bin, "gui2"),
			"PYTHONDONTWRITEBYTECODE=1",          // An ignored __pycache__ would keep a finished worktree for good.
			"GUI2_INSTRUCTION="+role.Instruction, // for Freehand, which puts it before the summary of a compaction if the first message goes
		),
	}
}

// papers is why another maker does not get this version of main, or empty.
func papers(p project.Project, maker, version string) (string, error) {
	if maker == "" {
		return "", nil
	}
	there, err := development.Workspace{Root: p.Workspace, Base: version}.Has(".gui2")
	if !there {
		return "", err
	}
	return papersOnMain(maker), nil
}

func (r Runner) launch(s *work.Store, run *Run) (err error) {
	a, w := run.Assignment, run.Workspace
	role := r.Implementer()
	inside, err := development.OpenClosed(r.Project, w.Root) // The list can have changed since the folder was made.
	if err != nil {
		return err
	}
	var entry work.Listed
	var not work.NotAllowed
	listed := false
	if len(a.Earlier) == 0 && a.Order.Model != "" { // A second implementer gets the role's own model.
		if entry, err = s.CheckModel(a.Order.Model, a.Order.Effort, inside == nil); err == nil {
			role.Model, listed = a.Order.Model, true
		} else if !errors.As(err, &not) {
			return err
		} // Otherwise the role's own can build it too, and nobody has to act.
	}
	if !listed { // That one needs no entry, but if it has one, that counts.
		if entry, err = s.CheckModel(role.Model, "", inside == nil); err != nil && !(errors.As(err, &not) && not.Absent) {
			return err
		}
	}
	role.Effort = cmp.Or(a.Order.Effort, entry.Effort, role.Effort)
	if entry.Maker != "" {
		listed = true
		if why, err := papers(r.Project, entry.Maker, w.Base); err != nil {
			return err
		} else if why != "" {
			return sessions.Refusal(why)
		}
	}
	log, err := os.Create(filepath.Join(run.Evidence, "stderr.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	dir := filepath.Dir(run.Evidence)
	lock := lockPath(dir, w.Root)
	h := r.headless(role, w.Root, lock)
	h.Connection = entry.Maker
	order, err := json.MarshalIndent(struct {
		work.Order
		Earlier []work.Earlier `json:",omitempty"`
	}{a.Order, a.Earlier}, "", "  ")
	if err != nil {
		return err
	}
	task := role.Instruction + "\n\n" + string(order) + ordered(development.Workspace{Root: r.Project.Workspace, Base: w.Base}, a.Order.Files)
	if err = os.WriteFile(filepath.Join(run.Evidence, "order.txt"), []byte(task), 0600); err != nil {
		return err
	}
	var read []string
	for _, e := range a.Earlier {
		if e.Worktree != "" {
			read = append(read, e.Worktree)
		}
	}
	serve, leave, err := r.enclose(&h, read)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, leave()) }()
	run.Outcome, err = start(h, task, log, func() error { return s.MayRun(a.Attempt) }, func(ref project.Session) error {
		h.Resume = &ref
		return serve(ref, errors.Join(s.Attach(work.Target{Attempt: a.Attempt, Root: w.Root, Base: w.Base, Session: ref}), remember(dir, lock, role.Name, listed, h, ref, read...)))
	})
	if err != nil {
		return err
	}
	if run.Outcome.Status != "done" && run.Outcome.Status != "replied" {
		return errors.New("uncertain worker exit; investigate original session")
	}
	return nil
}
