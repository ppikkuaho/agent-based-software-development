package execution

import (
	"errors"
	"io"
	"os"
	"syscall"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// A pipe wakes the existing lock holder, never a new worker. It carries no
// authority or message content. Work retains the reply across races and exit.
func signal(dir, ticket string) error {
	f, err := os.OpenFile(lockPath(dir, ticket)+".reply", os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENXIO) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte{1})
	return err
}

func Answer(p project.Project, s *work.Store, manager project.Session, ref work.QuestionRef, body string) error {
	if err := s.Answer(manager, ref, body); err != nil {
		return err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return err
	}
	return signal(dir, ref.Ticket)
}

// A reply can arrive while paused. On explicit resume, let the existing
// owners recheck the same durable waits; no start follows from this signal.
func Resume(p project.Project, s *work.Store, manager project.Session) error {
	if err := s.Pause(manager, false); err != nil {
		return err
	}
	inv, err := work.Inspect(p)
	if err != nil {
		return err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return err
	}
	var problems error
	for _, item := range inv.Attempts {
		if item.WaitingFor != "" {
			problems = errors.Join(problems, signal(dir, item.Ticket))
		}
	}
	return problems
}

func await(dir string, s *work.Store, t work.Target) (*work.Question, error) {
	name := lockPath(dir, t.Ticket) + ".reply"
	if err := syscall.Mkfifo(name, 0600); err != nil {
		return nil, err
	}
	defer os.Remove(name)
	pipe, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	for {
		// Check after registering the listener, so even an answer before the
		// wait (or between the check and Read) cannot fall through the gap.
		q, err := s.TakeReply(t)
		if !errors.Is(err, work.ErrWaiting) && !errors.Is(err, work.ErrPaused) {
			return q, err
		}
		var wake [1]byte
		if _, err = io.ReadFull(pipe, wake[:]); err != nil {
			return nil, err
		}
	}
}

// The original Freehand process has signed out blocked. Keep its process
// lock and charge until the answer returns it to this same assignment.
func (r Runner) continueWaiting(s *work.Store, run *Run, h sessions.Headless, log io.Writer, attach func(project.Session) error) error {
	for {
		a := run.Assignment.Attempt
		pending, err := s.Waiting(a)
		if err != nil || pending == nil {
			return err
		}
		if run.Outcome.Status != "done" && run.Outcome.Status != "replied" {
			return errors.New("uncertain exit before wait; investigate original session")
		}
		ref := run.Outcome.Session
		t, err := s.Target(a, ref)
		if err != nil {
			return err
		}
		dir, err := r.Project.ExistingOperations()
		if err != nil {
			return err
		}
		msg, err := await(dir, s, t)
		if err != nil {
			return err
		}
		text, err := sessions.Reply(*msg.Relay, ref, msg.QuestionRef, msg.Answer)
		if err != nil {
			return err
		}
		h.Resume = &ref
		if err = s.MayRun(a); err != nil {
			return err
		}
		next, err := h.Start(text, log, attach)
		if err != nil {
			return err
		}
		run.Outcome = next
		if next.Status != "replied" {
			return errors.New("reply delivery not confirmed; inspect original session before retrying")
		}
		if err = s.Delivered(msg.QuestionRef, next.Session); err != nil {
			return err
		}
	}
}
