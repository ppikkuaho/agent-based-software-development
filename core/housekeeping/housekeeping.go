// Package housekeeping has the pause, the version in use and the backup.
package housekeeping

import "core/storage"

// Door is all that the other parts know of Housekeeping.
type Door interface {
	// Paused is asked before an agent's turn begins and before main moves. In a
	// pause neither happens; tests and checks still start, and their results wait.
	// Until the pause is built the answer is no.
	Paused(a *storage.Act) bool

	// Pause begins the pause and records why.
	Pause(a *storage.Act, why string)

	// Resume ends the pause.
	Resume(a *storage.Act)
}

type door struct{}

// New makes the part.
func New(s *storage.Store) Door { return door{} }

func (door) Paused(a *storage.Act) bool { return false }

func (door) Pause(a *storage.Act, why string) { panic("not built yet: housekeeping.Pause") }

func (door) Resume(a *storage.Act) { panic("not built yet: housekeeping.Resume") }
