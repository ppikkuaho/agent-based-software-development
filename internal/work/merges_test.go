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

// Protects: the time in line, in the figures and in the notice of slow merges.
// It counts from the first time that a commit was handed in, also if the call
// was cut off and repeated, and not from that of a commit it replaced.
func TestSubmissionKeepsItsTime(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	a := f.start("T", f.order(f.plan(f.read, "read", "", "T"), "T")).Attempt
	submit := func(revision string) *work.Merge {
		t.Helper()
		time.Sleep(2 * time.Millisecond) // So that a new time is another one.
		m, err := f.s.Submit(work.Merge{Attempt: a, Who: "worker", Revision: revision})
		f.must(err)
		if m.Revision != revision || m.Answer != nil {
			t.Fatalf("not looked at again: %+v", m)
		}
		return m
	}
	first := submit("one")
	if again := submit("one"); again.ID != first.ID || again.Submitted != first.Submitted {
		t.Errorf("handed in again: %+v, first %+v", again, first)
	}
	f.must(f.s.EndTry(*first, work.MergeAnswer{Outcome: work.StillWaits, Commit: "one", Reason: "held"}))
	if again := submit("one"); again.ID != first.ID || again.Submitted != first.Submitted {
		t.Errorf("handed in again after a try: %+v, first %+v", again, first)
	}
	other := submit("two")
	if other.ID != first.ID || other.Submitted == first.Submitted {
		t.Errorf("another commit: %+v, first %+v", other, first)
	}
	f.must(f.s.EndTry(*other, work.MergeAnswer{Outcome: work.NotMerged, Commit: "two"}))
	if again := submit("two"); again.ID == other.ID || again.Submitted == other.Submitted {
		t.Errorf("after a refusal: %+v, before %+v", again, other)
	}
}
