package housekeeping_test

import (
	"testing"

	"core/housekeeping"
	"core/storage"
)

// In a pause nothing reaches main, also after the program was started again.
func TestPauseLastsUntilResume(t *testing.T) {
	home := t.TempDir()
	// run is one run of the program, from its start to its end.
	run := func(when string, want bool, do func(d housekeeping.Door, a *storage.Act)) {
		t.Helper()
		s, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := housekeeping.New(s, func() {})
		s.Act(func(a *storage.Act) error {
			d.Start(a)
			if got := d.Paused(a); got != want {
				t.Errorf("%s: Paused says %v", when, got)
			}
			return nil
		})
		s.Act(func(a *storage.Act) error { do(d, a); return nil })
	}
	run("at first", false, func(d housekeeping.Door, a *storage.Act) { d.Pause(a, "main is being moved") })
	run("after Pause", true, func(d housekeeping.Door, a *storage.Act) { d.Resume(a) })
	run("after Resume", false, func(housekeeping.Door, *storage.Act) {})
}
