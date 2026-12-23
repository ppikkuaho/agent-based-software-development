package execution

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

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
	if sessions.SignalInput(to) == nil {
		return
	}
	var err error
	if to == p.Manager {
		err = errors.New("manager is not running; it takes this when the user resumes it")
	} else {
		err = startReceiver(p, to)
	}
	if err != nil {
		_ = s.Undelivered(to, err.Error())
	}
}

func startReceiver(p project.Project, to project.Session) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(bin), "gui2"), "session-turn", p.Workspace, to.ID)
	cmd.Dir = p.Workspace
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "TZ=Europe/Helsinki"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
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
	// A free lock does not prove that a killed turn's command has stopped.
	activity, err := sessions.Inspect(*h.Resume, h.Directory)
	if err == nil && (activity.Busy || activity.UnfinishedTools != 0) {
		err = fmt.Errorf("inspect the session first: still running %t, commands without a result %d", activity.Busy, activity.UnfinishedTools)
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

// park keeps the runner, its lock and its charge while the worker waits. Any
// input reaches the worker as an ordinary turn. Only a reply it has taken ends
// the wait, and the worker may then register another.
func (r Runner) park(s *work.Store, run *Run, h sessions.Headless, log io.Writer) error {
	pipe, err := sessions.ListenInput(*h.Resume)
	if err != nil {
		return err
	}
	defer pipe.Close()
	for {
		if message, err := s.Waiting(run.Assignment.Attempt); err != nil || message == 0 {
			return err
		}
		out, err := inputTurn(s, h, log)
		if out != nil {
			run.Outcome = *out
		}
		if err != nil {
			return err
		}
		if out == nil {
			if _, err = pipe.Read(make([]byte, 64)); err != nil {
				return err
			}
		}
	}
}

// Resume lifts the pause and tells the conversations that have held input.
func Resume(p project.Project, s *work.Store, manager project.Session) error {
	if err := s.Pause(manager, false); err != nil {
		return err
	}
	held, err := s.PendingRecipients()
	for _, m := range held {
		Notify(p, s, m.Recipient())
	}
	return err
}
