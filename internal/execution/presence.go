package execution

import (
	"errors"
	"os"
	"path/filepath"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// Presence says who is at work at this moment. It asks the locks without
// taking any, so a start or a message at the same moment is not disturbed.
type Presence struct{ dir string }

func Present(p project.Project) (Presence, error) {
	dir, err := p.ExistingOperations()
	return Presence{dir}, err
}

// Ticket says whether the implementer of the ticket is at work.
func (w Presence) Ticket(t work.TicketProgress) (bool, error) {
	return ticketAtWork(w.dir, work.Outstanding{Attempt: t.Attempt, Target: t.Target})
}

// Role says the same of any other role.
func (w Presence) Role(a work.Agent) (bool, error) {
	return atWork(initialLock(w.dir, a.Job), a.Session)
}

// Continued says whether a process looks for what can start or be merged. The
// end of every agent's turn sets one off too.
func (w Presence) Continued() (bool, error) { return held(filepath.Join(w.dir, "continue.lock")) }

// atWork says whether somebody is at work: a process holds the lock of the
// work, or the conversation still has one. An agent can outlive its runner.
// The agent is nil if its start was never confirmed.
func atWork(lock string, agent *project.Session) (bool, error) {
	live, err := held(lock)
	if live || err != nil || agent == nil {
		return live, err
	}
	return sessions.HasProcess(*agent)
}

func ticketAtWork(dir string, a work.Outstanding) (bool, error) {
	return atWork(lockPath(dir, rootOf(dir, a)), workerOf(a))
}

func workerOf(a work.Outstanding) *project.Session {
	if a.Target == nil {
		return nil
	}
	return &a.Target.Session
}

// held is no for a lock that nobody has ever taken.
func held(path string) (bool, error) {
	live, err := project.Held(path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return live, err
}
