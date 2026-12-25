package words

import (
	"strings"
	"testing"
	"time"
)

// Whoever says 09:40 gets the next one, not one that is a day late or already past.
func TestATimeIsTheNextOne(t *testing.T) {
	for _, c := range []struct{ now, words, want string }{
		{"2026-12-26 09:39", "after 09:40", "2026-12-26 09:40"},
		{"2026-12-26 09:41", "after 09:40", "2026-12-27 09:40"},
		{"2026-12-26 09:41", "after 41 42 2026-12-28 09:40", "2026-12-28 09:40"},
		{"2026-12-26 01:10", "after 2026-01-02 09:00", "2026-01-02 09:00 has passed, it is 2026-12-26 01:10. Nothing was done."},
	} {
		now, _ := time.ParseInLocation("2006-01-02 15:04", c.now, time.Local)
		after, err := parseAfter(strings.Fields(c.words), now)
		got := after.Time.Format("2006-01-02 15:04")
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q at %s is %s, not %s", c.words, c.now, got, c.want)
		}
	}
}
