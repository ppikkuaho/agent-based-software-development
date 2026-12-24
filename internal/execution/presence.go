package execution

import (
	"errors"
	"os"
	"path/filepath"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Presence says who is at work at this moment. It asks the locks without
// taking any, so a start or a message at the same moment is not disturbed.
type Presence struct{ dir string }

func Present(p project.Project) (Presence, error) {
	dir, err := p.ExistingOperations()
	return Presence{dir}, err
}

// Ticket says whether a process holds the ticket: its implementer has a turn.
func (w Presence) Ticket(t work.TicketProgress) (bool, error) {
	return held(lockPath(w.dir, rootOf(w.dir, work.Outstanding{Attempt: t.Attempt, Target: t.Target})))
}

// Role says the same of any other job.
func (w Presence) Role(job string) (bool, error) { return held(initialLock(w.dir, job)) }

// Continued says whether a process looks for what can start or be merged. The
// end of every agent's turn sets one off too.
func (w Presence) Continued() (bool, error) { return held(filepath.Join(w.dir, "continue.lock")) }

// held is no for a lock that nobody has ever taken.
func held(path string) (bool, error) {
	live, err := project.Held(path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return live, err
}
