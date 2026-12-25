// Package housekeeping has the pause, the version in use and the backup.
package housekeeping

import (
	"time"

	"core/housekeeping/internal/copies"
	"core/housekeeping/internal/pause"
	"core/housekeeping/internal/versions"
	"core/storage"
)

// Door is all that the other parts know of Housekeeping.
type Door interface {
	// Paused is asked before an agent's turn begins and before main moves. In a
	// pause neither happens; tests and checks still start, and their results wait.
	Paused(a *storage.Act) bool

	// Pause begins the pause and records why. In a pause it only replaces the reason.
	Pause(a *storage.Act, why string)

	// Resume ends the pause.
	Resume(a *storage.Act)

	// Use brings the version in folder into use, once the act is recorded; the
	// program ends for it. If the new version does not come up, the one before goes
	// on. It returns an error if folder is none that core/build.sh has made, and
	// while another version is still coming, which the error names.
	Use(a *storage.Act, folder string) error

	// Start goes on with what is still open, after the program has started. It is
	// the last in the first act: all other parts have started.
	Start(a *storage.Act)
}

type door struct {
	copies   *copies.Copies
	versions *versions.Versions
	news     chan struct{} // has room for one, so nobody waits to wake the loop
}

// New makes the part. end ends the program in good order; it does not wait for
// that, and may be called more than once.
func New(s *storage.Store, end func()) Door {
	return &door{copies.New(s), versions.New(s, end), make(chan struct{}, 1)}
}

func (d *door) Paused(a *storage.Act) bool { return pause.Paused(a) }

func (d *door) Pause(a *storage.Act, why string) { pause.Pause(a, why) }

func (d *door) Resume(a *storage.Act) { pause.Resume(a) }

func (d *door) Use(a *storage.Act, folder string) error {
	if err := d.versions.Use(a, folder); err != nil {
		return err
	}
	a.After(d.wake)
	return nil
}

func (d *door) Start(a *storage.Act) { a.After(d.loop) }

func (d *door) wake() {
	select {
	case d.news <- struct{}{}:
	default:
	}
}

// loop has the slow work of versions and copies, one Step after the other, so the
// two never meet. Each Step is called outside an act: at the start, after each Use,
// and at the time again that it returned; the zero time asks for none. Because one
// loop serves both, a Step also comes when only the other has something to do.
func (d *door) loop() {
	for {
		var next <-chan time.Time
		if again := earlier(d.versions.Step(), d.copies.Step()); !again.IsZero() {
			next = time.After(time.Until(again))
		}
		select {
		case <-d.news:
		case <-next:
		}
	}
}

// earlier is the earlier of two times, of which the zero time is none.
func earlier(x, y time.Time) time.Time {
	if x.IsZero() || !y.IsZero() && y.Before(x) {
		return y
	}
	return x
}
