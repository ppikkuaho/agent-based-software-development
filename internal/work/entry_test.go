package work_test

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func TestProductionEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(p project.Project) *work.Store {
		t.Helper()
		s, err := work.Open(p)
		must(err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	inspect := func(p project.Project) work.Inventory { t.Helper(); v, err := work.Inspect(p); must(err); return v }
	p, err := project.Establish(manager, "test", filepath.Join(home, "prepared"))
	must(err)
	if v := inspect(p); v.Entry != nil || v.Slots != nil {
		t.Fatal("setup started production")
	}
	s := open(p)
	brief, err := p.Retain("project assignment")
	must(err)
	req := work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"}
	if _, err = s.Begin(project.Session{Home: home, ID: "other"}, req); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("wrong manager", err)
	}
	bad := req
	bad.VerificationRef = ""
	if _, err = s.Begin(manager, bad); err == nil {
		t.Fatal("missing verification")
	}
	bad = req
	bad.AuthorizationRef = " "
	if _, err = s.Begin(manager, bad); err == nil {
		t.Fatal("began without a go-ahead")
	}
	if err = s.Pause(manager, true); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("paused what has not begun", err)
	}
	if inspect(p).Entry != nil {
		t.Fatal("refusal left jobs")
	}
	type result struct {
		entry work.Entry
		err   error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, handle := range []*work.Store{s, open(p)} {
		go func() { <-start; e, err := handle.Begin(manager, req); results <- result{e, err} }()
	}
	close(start)
	first, other := <-results, <-results
	must(first.err)
	must(other.err)
	e := first.entry
	if e != other.entry || e.Manager != manager || e.Production != req || e.CoordinatorJob == "" || e.ArchitectureJob == "" || e.ArchitectureJob == e.CoordinatorJob {
		t.Fatal(first, other)
	}
	must(s.Pause(manager, true))
	again, err := open(p).Begin(manager, req)
	must(err)
	if v := inspect(p); again != e || v.Entry == nil || *v.Entry != e || !v.Paused || v.Slots != nil {
		t.Fatal("lost or changed entry", again, v)
	}
	bad = req
	bad.AssignmentRevision = "r2"
	if _, err = s.Begin(manager, bad); !errors.Is(err, work.ErrChanged) {
		t.Fatal("replaced entry", err)
	}

	normal, err := project.Establish(project.Session{Home: home, ID: "second"}, "test", filepath.Join(home, "normal"))
	must(err)
	independent := open(normal)
	if _, err = independent.Begin(normal.Manager, req); err == nil || inspect(normal).Entry != nil {
		t.Fatal("began without the actual assignment in this project")
	}
	text, err := p.Revision(brief)
	must(err)
	req.AssignmentRevision, err = normal.Retain(text)
	must(err)
	_, err = independent.Begin(normal.Manager, req)
	must(err)
	if v := inspect(normal); v.Entry == nil || v.Slots != nil {
		t.Fatal("invented an allowance", v)
	}
	if _, err = independent.Take("T", "r1"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("started without an allowance", err)
	}
	must(independent.Pause(normal.Manager, true))
	if v := inspect(normal); !v.Paused || v.Slots != nil {
		t.Fatal("normal-only pause needs no implementation allowance", v)
	}
	must(independent.Pause(normal.Manager, false))
	if v := inspect(normal); v.Paused || v.Entry == nil {
		t.Fatal("resume lost the entry", v)
	}

}

// Existing projects have the grant of the assisted trial, in a table that this
// build does not know. Opening one must neither fail, nor resume its production,
// nor let another manager in.
func TestProjectWithATrialGrantOpensAsItWas(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "old"))
	must(err)
	s, err := work.Open(p)
	must(err)
	a, err := s.Take("T", worktest.Production(t, p, s, 1)("T"))
	must(err)
	must(s.Pause(manager, true))
	must(s.Close())
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS authority(singleton INTEGER PRIMARY KEY,manager_home TEXT NOT NULL,manager_id TEXT NOT NULL,decision TEXT NOT NULL,slots INTEGER NOT NULL,paused INTEGER NOT NULL DEFAULT 0);
 INSERT INTO authority VALUES(1,?,?,'trial',1,0)`, manager.Home, manager.ID)
	must(err)

	// The records themselves name the manager, whatever the project's binding says.
	bindings, err := filepath.Glob(filepath.Join(home, ".local/share/gui2/projects/*.json"))
	must(err)
	text, err := os.ReadFile(bindings[0])
	must(err)
	must(os.WriteFile(bindings[0], bytes.Replace(text, []byte(`"manager"`), []byte(`"other"`), 1), 0600))
	other, err := project.Open(p.Workspace)
	must(err)
	if s, err = work.Open(other); err == nil || !strings.Contains(err.Error(), "another manager") {
		t.Fatal("opened for ", other.Manager.ID, err)
	}
	must(os.WriteFile(bindings[0], text, 0600))
	s, err = work.Open(p)
	must(err)
	defer s.Close()
	if err = s.MayRun(a.Attempt); !errors.Is(err, work.ErrPaused) {
		t.Fatal("lost the pause", err)
	}
	must(s.Pause(manager, false))
	must(s.MayRun(a.Attempt))
}

// When production stood still, and how many could have worked, is read long
// afterwards from these rows. A missing one gives a wrong figure and no error.
func TestChangesOfPauseAndImplementersAreKept(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manager := project.Session{Home: home, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 2)
	must(s.SetAllowance(manager, "another reason", 2)) // the same number
	must(s.Pause(manager, false))                      // as it was
	must(s.Pause(manager, true))
	must(s.Pause(manager, true))
	must(s.SetAllowance(manager, "none", 0))
	must(s.Pause(manager, false))
	if err = s.Pause(project.Session{Home: home, ID: "other"}, true); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	rows, err := db.Query(`SELECT recorded,printf('%d %s %s',paused,coalesce(slots,'unset'),coalesce(session,'nobody')) FROM production_changes ORDER BY rowid`)
	must(err)
	defer rows.Close()
	var got []string
	var last time.Time
	for rows.Next() {
		var recorded, row string
		must(rows.Scan(&recorded, &row))
		at, err := time.Parse(time.RFC3339Nano, recorded)
		must(err)
		if at.Before(last) {
			t.Fatal("not in the order of time", recorded)
		}
		last, got = at, append(got, row)
	}
	must(rows.Err())
	if want := []string{"0 unset nobody", "0 2 manager", "1 2 manager", "1 0 manager", "0 0 manager"}; !slices.Equal(got, want) {
		t.Fatalf("kept %q, want %q", got, want)
	}

	// What counts is the one row that is overwritten, whatever these say.
	_, err = db.Exec(`UPDATE production_changes SET paused=1,slots=7`)
	must(err)
	if v, err := work.Inspect(p); err != nil || v.Paused || v.Slots == nil || *v.Slots != 0 {
		t.Fatal("the kept rows were asked what holds now", v, err)
	}
}
