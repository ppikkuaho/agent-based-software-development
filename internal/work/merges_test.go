package work_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/work"
)

// Protects: the waiting times in the records. The row of an earlier build has no
// beginning, and none is made up for it. If such a build answers a change that
// this one has tried, no beginning of an earlier try stays in the row.
func TestBeginningIsOnlyThatOfTheLastTry(t *testing.T) {
	f := producing(t)
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()
	m, err := f.s.Submit(work.Merge{Who: work.Outside, Revision: "commit"})
	f.must(err)
	began := time.Now()
	for _, c := range []struct {
		name  string
		began time.Time
	}{{"an earlier build", time.Time{}}, {"this build", began}, {"an earlier build after this one", time.Time{}}} {
		// Without a beginning the text is what an earlier build writes.
		f.must(f.s.EndTry(*m, work.MergeAnswer{Outcome: work.StillWaits, Commit: "commit", Reason: "held", Began: c.began}))
		row, err := f.s.Merge(m.ID)
		f.must(err)
		h, err := f.s.History()
		f.must(err)
		past := h.Merges[len(h.Merges)-1]
		if !row.Answer.Began.Equal(c.began) || !past.Began.Equal(c.began) || row.Answer.Reason != "held" || past.Reason != "held" {
			t.Errorf("%s: %+v, and in the history %+v", c.name, row.Answer, past)
		}
		var text string
		f.must(db.QueryRow(`SELECT result FROM merges WHERE id=?`, m.ID).Scan(&text))
		if strings.Contains(text, "Began") == c.began.IsZero() {
			t.Errorf("%s: %s", c.name, text)
		}
	}
}
