package execution

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A project without long tests must not pay for a test engineer, and one with
// them gets one, not one for each result. Its work never ends, so a reminder
// would wake it for ever. News about main must reach somebody before it is
// there too. No other test has a long test's result.
func TestTestEngineerStartsOnceAndOwesNothing(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("assignment")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	start := func(job string) project.Session {
		t.Helper()
		r, err := s.ReserveInitial(entry, job, t.TempDir())
		must(err)
		session := project.Session{Home: root, ID: "session of " + job}
		must(s.AttachInitial(r, session))
		return session
	}
	due := func(want bool) {
		t.Helper()
		starts, err := s.FirstStarts()
		must(err)
		if slices.ContainsFunc(starts, func(f work.FirstStart) bool { return f.Job == "test-engineer" }) != want {
			t.Fatal("due", starts, "want", want)
		}
	}
	// A message gives its recipient a turn, which does nothing here.
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	hears := func(commit string, to project.Session) {
		t.Helper()
		must(MainFails(p, s)(commit, "go", "file"))
		if held, err := s.Pending(to); err != nil || len(held) != 1 || held[0].Text != mainFails(commit, "go", "file") {
			t.Fatal(to.ID, "was told", held, err)
		}
	}
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	ended := func(version string) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO trials VALUES('story',?,'b','e','unknown','f')`, version)
		must(err)
	}

	coordinator := start(entry.CoordinatorJob)
	due(false)
	ended("one")
	due(true)
	hears("one", coordinator)
	engineer := start("test-engineer")
	ended("two")
	due(false)
	hears("two", engineer)
	owed, err := s.Owed()
	must(err)
	if slices.ContainsFunc(owed, func(o work.Owed) bool { return o.Job == "test-engineer" }) {
		t.Fatal("it would be reminded", owed)
	}
}
