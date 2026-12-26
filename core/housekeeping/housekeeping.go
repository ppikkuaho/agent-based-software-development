// Package housekeeping has the pause, the version in use and the backup.
package housekeeping

import (
	"log"
	"os"
	"os/exec"
	"slices"
	"time"

	"core/housekeeping/internal/copies"
	"core/housekeeping/internal/pause"
	"core/housekeeping/internal/versions"
	"core/storage"
)

// Pause is one that is on, of one project or of all.
type Pause = pause.Pause

// Copy is how the nightly copy stands: whether it is late, and why the last try failed.
type Copy = copies.Report

// Report is how the program stands.
type Report struct {
	Pauses         []Pause // that of all first; none: nothing is paused
	Version        string  // the folder of the program that answers, also while it is on trial
	Commit         string  // what it was built from, and whether files were changed; "" if the build does not say
	Copy           Copy
	Coming         string // a version whose exchange is still going on
	Failed, Reason string // the last one, if it did not come into use, and what it said
}

// Door is all that the other parts know of Housekeeping.
type Door interface {
	// Paused says if all projects are paused, or this one. It is asked before an agent's
	// turn begins and before the merge queue takes a step. In a pause neither happens, so
	// no check begins and main stands still, but the person's own word still begins a turn
	// of the manager. What runs goes on to its end, tests still start, and results wait.
	Paused(a *storage.Act, project string) bool

	// Pause pauses project, or all if it is "", and records who has set it, whether that
	// was the user, and why. In that same pause it only replaces these, but one of the user
	// stays theirs. Who may replace or end it, the caller decides.
	Pause(a *storage.Act, project, by string, byUser bool, why string)

	// PauseOf gives the pause of project alone, or that of all if it is "". False: it is not on.
	PauseOf(a *storage.Act, project string) (Pause, bool)

	// Resume ends the pause of project, or that of all if it is "". Neither ends the other.
	// said is kept with it: the words of the user that end it, "" if there are none.
	Resume(a *storage.Act, project, said string)

	// Look says how the program stands.
	Look(a *storage.Act) Report

	// Use brings the version in folder into use, once the act is recorded; the
	// program ends for it. If the new version does not come up, the one before goes
	// on. It returns an error if folder is none that core/build.sh has made, and
	// while another version is still coming, which the error names.
	Use(a *storage.Act, folder string) error

	// Alarm has the script tell bring the person a word, and does not wait for it. Call it
	// as long as there is reason: tell knows how often to show it. Without tell it is silent.
	Alarm(text string)

	// Start goes on with what is still open, after the program has started. It is
	// the last in the first act: all other parts have started.
	Start(a *storage.Act)
}

type door struct {
	copies   *copies.Copies
	versions *versions.Versions
	tell     string        // the path of the script
	news     chan struct{} // has room for one, so nobody waits to wake the loop
}

// New makes the part. end ends the program in good order; it does not wait for
// that, and may be called more than once.
func New(s *storage.Store, end func()) Door {
	return &door{copies.New(s), versions.New(s, end), s.Folder("housekeeping") + "/tell", make(chan struct{}, 1)}
}

func (d *door) Paused(a *storage.Act, project string) bool {
	return slices.ContainsFunc(pause.Look(a), func(p Pause) bool { return p.Project == "" || p.Project == project })
}

func (d *door) Pause(a *storage.Act, project, by string, byUser bool, why string) {
	pause.Begin(a, project, by, byUser, why)
}

func (d *door) PauseOf(a *storage.Act, project string) (Pause, bool) { return pause.Of(a, project) }

func (d *door) Resume(a *storage.Act, project, said string) { pause.End(a, project, said) }

func (d *door) Look(a *storage.Act) (r Report) {
	r.Pauses = pause.Look(a)
	r.Version, r.Commit = versions.Own()
	r.Copy = d.copies.Look(a)
	r.Coming, r.Failed, r.Reason = versions.Look(a)
	return r
}

func (d *door) Use(a *storage.Act, folder string) error {
	if err := d.versions.Use(a, folder); err != nil {
		return err
	}
	a.After(d.wake)
	return nil
}

func (d *door) Alarm(text string) {
	if _, err := os.Stat(d.tell); err != nil {
		return
	}
	go func() {
		if said, err := exec.Command("sh", d.tell, text).CombinedOutput(); err != nil {
			log.Printf("housekeeping: tell failed: %v: %s", err, said)
		}
	}()
}

func (d *door) Start(a *storage.Act) {
	pause.Start(a)
	a.After(d.loop)
}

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
