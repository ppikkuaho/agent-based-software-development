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

	// Use brings the version in folder into use, once the act is recorded; the
	// program ends for it. If the new version does not come up, the one before goes
	// on. It returns an error if folder is none that core/build.sh has made.
	Use(a *storage.Act, folder string) error

	// Start goes on with what is still open, after the program has started. It is
	// the last in the first act: all other parts have started. Until there is
	// something to go on with, it does nothing.
	Start(a *storage.Act)
}

type door struct{}

// New makes the part. end ends the program in good order; it does not wait for
// that, and may be called more than once. Nothing calls it yet.
func New(s *storage.Store, end func()) Door { return door{} }

func (door) Paused(a *storage.Act) bool { return false }

func (door) Pause(a *storage.Act, why string) { panic("not built yet: housekeeping.Pause") }

func (door) Resume(a *storage.Act) { panic("not built yet: housekeeping.Resume") }

func (door) Use(a *storage.Act, folder string) error { panic("not built yet: housekeeping.Use") }

func (door) Start(a *storage.Act) {}
