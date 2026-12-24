package work_test

import (
	"testing"

	"gui2/internal/work"
)

// Whatever is good comes into use with nobody watching. A wrong yes puts a
// faulty version under every agent, a wrong no keeps all later ones out.
func TestGoodVersion(t *testing.T) {
	f := producing(t)
	tests := map[string]bool{"start": true, "story": true, "crash": false}
	for _, c := range []struct {
		test, version, outcome string
		one, two               bool // whether these versions are good after it
	}{
		{"start", "one", work.Pass, false, false},
		{"story", "one", work.Pass, true, false}, // crash has never run
		{"crash", "one", work.Fail, false, false},
		{"start", "two", work.Pass, false, false},
		{"story", "two", work.Unknown, false, false},
		{"crash", "two", work.Unknown, false, false}, // the failure is still its last judgment
		{"crash", "two", work.Pass, true, false},
		{"story", "two", work.Pass, true, true},
		{"start", "three", work.Fail, true, true}, // a marked test speaks for its version only
	} {
		f.must(f.s.RecordTrial(work.Trial{Test: c.test, Version: c.version, Began: "b", Ended: "e", Outcome: c.outcome, Folder: "f"}))
		for version, want := range map[string]bool{"one": c.one, "two": c.two} {
			if good, err := f.s.Good(version, tests); err != nil || good != want {
				t.Fatalf("after %s %s on %s: %s is good %v, want %v, %v", c.test, c.outcome, c.version, version, good, want, err)
			}
		}
	}
}
