package work_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"gui2/internal/work"
)

// A question that goes through many records and takes the place of who records
// makes everybody else wait, and after five seconds they are refused. So here
// somebody has that place all the time, and each is answered.
func TestALongQuestionLeavesThePlaceToWhoRecords(t *testing.T) {
	f := producing(t)
	f.review(f.edit, f.edit.Release, "hold") // Assign has nothing to record.
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite")+"?_txlock=immediate")
	f.must(err)
	defer db.Close()
	recording, err := db.Begin()
	f.must(err)
	defer recording.Rollback()
	for name, ask := range map[string]func() error{
		"Progress":     func() error { _, err := f.s.Progress(); return err },
		"Done":         func() error { _, err := f.s.Done(); return err },
		"OpenFindings": func() error { _, err := f.s.OpenFindings(); return err },
		"FirstStarts":  func() error { _, err := f.s.FirstStarts(); return err },
		"Assign":       func() error { _, err := f.s.Assign(); return err },
		"Judgments":    func() error { _, err := f.s.Judgments(); return err },
		"Demands":      func() error { _, err := f.s.Demands(work.Supply{}); return err },
		"Decisions":    func() error { _, err := f.s.Decisions(); return err },
	} {
		if err := ask(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The records can change between a question and the write that follows from its
// answer. The write has to look at the records themselves.
func TestAnOldAnswerIsNotCarriedOut(t *testing.T) {
	f := producing(t)
	f.plan(f.read, "read", "", "T") // The planner is free.
	due := func() work.FirstStart {
		t.Helper()
		all := starting(t, f.s, work.Planning)
		if len(all) != 1 || all[0].Planning.Output != f.edit.Output {
			t.Fatal("due", all)
		}
		return all[0]
	}
	returned := func(want string) {
		t.Helper()
		if got, err := f.s.Returned(); err != nil || !slices.Equal(got, []string{want}) {
			t.Fatal("returned", got, err, "want", want)
		}
	}
	stale := func(err error) {
		t.Helper()
		if !errors.Is(err, work.ErrStale) {
			t.Fatal("an old answer was carried out, or refused for another reason:", err)
		}
	}

	answer := due()
	held := f.review(f.edit, f.edit.Release, "hold")
	stale(f.s.AssignPlanning(work.Planner, answer.Planning))
	_, err := f.s.TakeFirstPlanning(answer.Job, answer.Planning, t.TempDir())
	stale(err)

	first := f.review(f.edit, held, "return")
	returned(first)
	released := f.review(f.edit, first, "release")
	stale(f.s.ReturnDesign(first))

	// Without a change in between, both are carried out.
	f.must(f.s.AssignPlanning(work.Planner, due().Planning))
	second := f.review(f.edit, released, "return")
	returned(second)
	f.must(f.s.ReturnDesign(second))
}
