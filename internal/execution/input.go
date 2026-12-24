package execution

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// recall is how a headless session was last started, so that it can have
// another turn in the same place and with the same tools. Lock names the job
// or ticket lock its runner holds. It is no additional lock.
type recall struct {
	Lock string
	sessions.Headless
}

func recallPath(dir, session string) string {
	return filepath.Join(dir, "session-"+session+".json")
}

func remember(dir, lock string, h sessions.Headless, ref project.Session) error {
	h.Resume = &ref
	// A receiver can read this before it holds the lock.
	name := recallPath(dir, ref.ID)
	if err := saveJSON(dir, filepath.Base(name)+".new", recall{lock, h}); err != nil {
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
	if held, err := s.Pending(ref); err == nil && len(held) != 0 {
		Notify(p, s, ref)
	}
}

// Receive gives a quiet headless conversation ordinary turns until it has
// taken its input, and records why if it cannot.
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

func receive(p project.Project, s *work.Store, ref project.Session) error {
	dir, err := p.ExistingOperations()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(recallPath(dir, ref.ID))
	if err != nil {
		return err
	}
	var c recall
	if err = json.Unmarshal(data, &c); err != nil {
		return err
	}
	if c.Resume == nil || *c.Resume != ref {
		return work.ErrAttempt
	}
	lock, err := lockJob(c.Lock, work.ErrOwned)
	if errors.Is(err, work.ErrOwned) {
		return nil // Its runner takes the input, or looks again on release.
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	log, err := os.OpenFile(filepath.Join(dir, "session-"+ref.ID+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if err = development.Restore(p, c.Directory); err != nil {
		return err
	}
	for {
		out, err := inputTurn(s, c.Headless, log)
		if err != nil {
			return err
		}
		if out == nil {
			break
		}
	}
	lock.Close()
	lookAgain(p, s, ref)
	Continue(p) // An agent has stopped.
	return nil
}

// inputTurn resumes the session with its oldest pending message as the prompt,
// as if it had been typed. The session takes any others itself at its next
// model request. The outcome is nil when there was nothing to deliver.
func inputTurn(s *work.Store, h sessions.Headless, log io.Writer) (*sessions.Outcome, error) {
	held, err := s.Pending(*h.Resume)
	if err != nil || len(held) == 0 {
		return nil, err
	}
	activity, err := sessions.Inspect(*h.Resume, h.Directory)
	if err == nil && activity.Busy {
		err = errors.New("the session is still running")
	}
	// A free lock does not prove that a killed turn's command has stopped. What
	// to do about it is the agent's to judge, but it has to know.
	for _, file := range activity.CutOff {
		if err == nil {
			_, err = s.Tell(*h.Resume, "cut off "+file, cutOff(file))
		}
	}
	if err != nil {
		return nil, err
	}
	m := held[0]
	out, err := h.Start(sessions.Attributed(m.From, m.ID, m.ReplyTo, m.Text), log, func() error {
		// Pause may have arrived while the command was prepared.
		held, err := s.Pending(*h.Resume)
		if err == nil && len(held) == 0 {
			err = work.ErrPaused
		}
		return err
	}, func(ref project.Session) error {
		if ref != *h.Resume {
			return work.ErrAttempt
		}
		return nil
	})
	if errors.Is(err, work.ErrPaused) {
		return nil, nil
	}
	if err == nil && out.Status != "done" && out.Status != "replied" {
		err = fmt.Errorf("conversation turn ended with status %q", out.Status)
	}
	if err == nil {
		if held, err = s.Pending(*h.Resume); err == nil && len(held) != 0 && held[0].ID == m.ID {
			err = fmt.Errorf("session ended its turn without taking message %d", m.ID)
		}
	}
	return &out, err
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
