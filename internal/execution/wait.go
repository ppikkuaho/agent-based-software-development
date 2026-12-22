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

// A process lost while parked can leave a named pipe. It has no durable
// contents and is reused only by the next holder of the ticket lock.
func listener(name string) (*os.File, error) {
	if err := syscall.Mkfifo(name, 0600); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		return nil, errors.New("unexpected object at wait notification path")
	}
	return os.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW, 0)
}

// Keep the process lock across every wait. Authenticate the recipient and
// reserve the answer only after Freehand preflight, immediately before spawn.
func (r Runner) continueWaiting(s *work.Store, run *Run, h sessions.Headless, log io.Writer, attach func(project.Session) error, ref project.Session) error {
	a := run.Assignment.Attempt
	pending, err := s.Waiting(a)
	if err != nil || pending == nil {
		return err
	}
	t, err := s.Target(a, ref)
	if err != nil {
		return err
	}
	dir, err := r.Project.ExistingOperations()
	if err != nil {
		return err
	}
	name := lockPath(dir, t.Ticket) + ".reply"
	pipe, err := listener(name)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	defer pipe.Close()
	h.Resume = &ref
	for {
		// Read after registering the listener, even if a reply arrived before Wait.
		msg, err := s.Waiting(a)
		if err != nil || msg == nil {
			return err
		}
		if msg.Relay != nil {
			text, err := sessions.Reply(*msg.Relay, ref, msg.QuestionRef, msg.Answer)
			if err != nil {
				return err
			}
			var issued *work.Question
			next, err := h.Start(text, log, func() error { var e error; issued, e = s.TakeReply(t); return e }, attach)
			if issued != nil && !next.ProcessStarted {
				return errors.Join(err, s.ReplyNotStarted(issued))
			}
			if err == nil {
				run.Outcome = next
				if next.Status != "replied" {
					return errors.New("reply delivery not confirmed; inspect original session before retrying")
				}
				if err = s.Delivered(msg.QuestionRef, next.Session); err != nil {
					return err
				}
				continue
			}
			if !errors.Is(err, work.ErrPaused) {
				return err
			}
		}
		var wake [1]byte
		if _, err = io.ReadFull(pipe, wake[:]); err != nil {
			return err
		}
	}
}
