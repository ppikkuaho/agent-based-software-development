package execution

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// recall says where a headless session is and how it is set, so that it can have
// another turn. The program and the environment in it are those of its first
// turn. Only an earlier build reads them, if one is used again. Lock names the
// job or ticket lock its runner holds. It is no additional lock. Role is the
// name in the settings; a conversation from before it was noted has none. Listed
// says that the list has to allow its model: it is the one that its order names,
// or one of another maker. Read
// has the folders of earlier implementers of the ticket, for the sandbox.
type recall struct {
	Lock, Role string
	Listed     bool     `json:",omitempty"`
	Read       []string `json:",omitempty"`
	sessions.Headless
}

func recallPath(dir, session string) string {
	return filepath.Join(dir, "session-"+session+".json")
}

func recalled(path string) (c recall, err error) {
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	return c, err
}

func remember(dir, lock, role string, listed bool, h sessions.Headless, ref project.Session, read ...string) error {
	h.Resume = &ref
	// A receiver can read this before it holds the lock.
	name := recallPath(dir, ref.ID)
	if err := saveJSON(dir, filepath.Base(name)+".new", recall{lock, role, listed, read, h}); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}

// Notify tells whoever runs the recipient that it has input. It does not wait
// for the recipient, and the message stays pending if this fails. A stopped
// manager stays stopped: only the user starts one.
func Notify(p project.Project, s *work.Store, to project.Session) {
	var err error
	if to != p.Manager {
		err = startReceiver(p, to)
	} else if sessions.SignalInput(to) != nil {
		err = errors.New("manager is not running; it takes this when the user resumes it")
	}
	if err != nil {
		_ = s.Undelivered(to, err.Error())
	}
}

func startReceiver(p project.Project, to project.Session) error {
	cmd, err := detach(p, "session-turn", p.Workspace, to.ID)
	if err == nil {
		go func() { _ = cmd.Wait() }() // The looking process lives long enough to leave a zombie.
	}
	return err
}

// lookAgain follows every release of a session's lock. A sender that found
// the lock held has already saved its message and left it to the holder.
func lookAgain(p project.Project, s *work.Store, ref project.Session) {
	if held, err := s.Wakes(ref); err == nil && len(held) != 0 {
		Notify(p, s, ref)
	}
}

// Receive gives a quiet headless conversation one ordinary turn with its input,
// and records why if it cannot.
func Receive(p project.Project, session string) error {
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	held, err := s.PendingRecipients()
	for _, m := range held {
		if ref := m.Recipient(); ref.ID == session {
			if e := receive(p, s, ref); e != nil {
				err = errors.Join(err, e, s.Undelivered(ref, e.Error()))
			}
		}
	}
	return err
}

// recalledRole is the conversation's role as it is set now, with the model and
// the effort that the conversation began with, and today's instruction. If no role was noted, the list of
// the project's conversations names the lasting ones. Any other is unknown, and
// nothing is set for it.
func (set Settings) recalledRole(s *work.Store, c recall) (sessions.Role, error) {
	if c.Role == "" {
		peers, err := s.Peers(project.Session{}, false)
		if err != nil {
			return sessions.Role{}, err
		}
		for _, p := range peers {
			if p.Session == c.Resume.ID {
				c.Role = p.Role
			}
		}
	}
	role := set.role(c.Role, guidance[c.Role])
	if c.Role == "implementer" {
		role = set.Implementer()
	}
	role.Model, role.Effort = c.Model, c.Effort
	return role, nil
}

func receive(p project.Project, s *work.Store, ref project.Session) error {
	dir, err := p.ExistingOperations()
	if err != nil {
		return err
	}
	c, err := recalled(recallPath(dir, ref.ID))
	if err != nil {
		return err
	}
	if c.Resume == nil || *c.Resume != ref {
		return work.ErrAttempt
	}
	set, err := ReadSettings(p)
	if err != nil {
		return err
	}
	own, err := sessions.OwnFolder()
	if err != nil {
		return err
	}
	set.Home = c.Home
	role, err := set.recalledRole(s, c)
	if err != nil {
		return err
	}
	r := Runner{Project: p, Bin: own, Settings: set}
	h := r.headless(role, c.Directory, c.Lock)
	h.Connection, h.Resume = c.Connection, c.Resume
	lock, err := lockJob(c.Lock, work.ErrOwned)
	if errors.Is(err, work.ErrOwned) {
		return nil // Its runner takes the input, or looks again on release.
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	if busy, err := sessions.HasProcess(ref); busy || err != nil {
		return err // It outlived its runner. It takes the input, or the next regular look tries again.
	}
	if c.Listed { // A conversation cannot change its model.
		inside, err := development.OpenClosed(p, c.Directory)
		if err != nil {
			return err
		}
		now, err := s.CheckModel(c.Model, "", inside == nil) // It keeps its effort too.
		if err == nil && now.Maker != c.Connection {
			err = work.NotAllowed{}
		}
		var not work.NotAllowed
		if errors.As(err, &not) {
			return errors.New(noLongerAllowed(c.Model, c.Connection, not))
		}
		if err != nil {
			return err
		}
	}
	log, err := os.OpenFile(filepath.Join(dir, "session-"+ref.ID+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if err = development.Restore(p, c.Directory); err != nil {
		return err
	}
	serve, leave, err := r.enclose(&h, c.Read)
	if err != nil {
		return err
	}
	out, err := inputTurn(s, h, log, serve)
	if err = errors.Join(err, leave()); err != nil {
		if cut, _ := sessions.WasCutOff(ref); cut && out != nil {
			lock.Close()
			Continue(p) // Nobody may be looking.
		}
		return err
	}
	lock.Close()
	lookAgain(p, s, ref) // More input gets a process of its own, of the build in use then.
	Continue(p)          // An agent has stopped.
	return nil
}

// inputTurn resumes the session with its oldest pending message as the prompt,
// as if it had been typed. The session takes any others itself at its next
// model request. The outcome is nil if no turn was tried.
func inputTurn(s *work.Store, h sessions.Headless, log *os.File, serve func(project.Session, error) error) (*sessions.Outcome, error) {
	held, err := s.Wakes(*h.Resume)
	if err != nil || len(held) == 0 {
		return nil, err
	}
	activity, err := sessions.Inspect(*h.Resume, h.Directory)
	if err == nil && activity.Busy {
		err = errors.New("the session is still running")
	}
	if err == nil {
		err = tellCut(s, *h.Resume, activity.CutOff)
	}
	if errors.Is(err, work.ErrPaused) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := held[0]
	out, err := start(h, sessions.Attributed(m.From, m.ID, m.ReplyTo, m.Text), log, func() error {
		// Pause may have arrived while the command was prepared.
		held, err := s.Wakes(*h.Resume)
		if err == nil && len(held) == 0 {
			err = work.ErrPaused
		}
		return err
	}, func(ref project.Session) error {
		if ref != *h.Resume {
			return serve(ref, work.ErrAttempt)
		}
		return serve(ref, nil)
	})
	if errors.Is(err, work.ErrPaused) {
		return nil, nil
	}
	if out.Status != "" && out.Status != "done" && out.Status != "replied" {
		err = failed(out) // Its exit status says less.
	}
	if err == nil {
		if held, err = s.Pending(*h.Resume); err == nil && slices.ContainsFunc(held, func(h work.Message) bool { return h.ID == m.ID }) {
			err = fmt.Errorf("session ended its turn without taking message %d", m.ID)
		}
	}
	return &out, err
}

// failed gives the reason of Freehand for a turn that ended without its work.
func failed(out sessions.Outcome) error {
	if out.Status == "stopped_usage_limit" || out.Status == "stopped_unanswered" { // both from claude.patch
		return fmt.Errorf(sessions.Unanswered+": %s", out.Summary)
	}
	return errors.New(cmp.Or(out.Summary, "conversation turn ended with status "+out.Status))
}

// Resume lifts the pause, tells the conversations that have held input and
// continues production.
func Resume(p project.Project, s *work.Store, manager project.Session) error {
	if err := s.Pause(manager, false); err != nil {
		return err
	}
	err := notifyAll(p, s)
	Continue(p)
	return err
}

// notifyAll tries every conversation that has not taken its input yet.
func notifyAll(p project.Project, s *work.Store) error {
	held, err := s.PendingRecipients()
	for _, m := range held {
		Notify(p, s, m.Recipient())
	}
	return err
}
