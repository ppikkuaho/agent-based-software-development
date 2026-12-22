package work_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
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
	if v := inspect(p); v.Entry != nil || v.Authorized {
		t.Fatal("setup started production")
	}
	s := open(p)
	must(s.AuthorizePrepared(manager, "trial", 1))
	if inspect(p).Entry != nil {
		t.Fatal("trial started normal production")
	}
	brief, err := p.Retain("project assignment")
	must(err)
	req := work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"}
	for _, ref := range []string{"", "trial", " trial "} {
		bad := req
		bad.AuthorizationRef = ref
		if _, err = s.Begin(manager, bad); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("invalid authority", err)
		}
	}
	if _, err = s.Begin(project.Session{Home: home, ID: "other"}, req); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("wrong manager", err)
	}
	bad := req
	bad.VerificationRef = ""
	if _, err = s.Begin(manager, bad); err == nil {
		t.Fatal("missing verification")
	}
	must(s.Pause(manager, true))
	if _, err = s.Begin(manager, req); !errors.Is(err, work.ErrPaused) {
		t.Fatal("began while paused", err)
	}
	if inspect(p).Entry != nil {
		t.Fatal("refusal left jobs")
	}
	must(s.Pause(manager, false))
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
	if v := inspect(p); again != e || v.Entry == nil || *v.Entry != e || !v.Paused || v.Slots == nil || *v.Slots != 1 {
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
	if v := inspect(normal); v.Entry == nil || v.Authorized || v.Slots != nil {
		t.Fatal("invented prepared grant or allowance", v)
	}
	if err = independent.AuthorizePrepared(normal.Manager, req.AuthorizationRef, 1); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("normal decision reused for prepared approval", err)
	}
	if _, err = independent.Take("T", "r1"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("prepared start leaked through normal entry", err)
	}
	must(independent.Pause(normal.Manager, true))
	if v := inspect(normal); !v.Paused || v.Authorized || v.Slots != nil {
		t.Fatal("normal-only pause needs no implementation allowance", v)
	}
	reopened := open(normal)
	must(reopened.AuthorizePrepared(normal.Manager, "separate trial", 1))
	if _, err = reopened.Take("T", "r1"); !errors.Is(err, work.ErrPaused) {
		t.Fatal("trial changed project pause", err)
	}
	must(independent.Pause(normal.Manager, false))
	if v := inspect(normal); v.Paused || !v.Authorized || v.Entry == nil {
		t.Fatal("resume lost authorization or entry", v)
	}

}

// Older stores kept pause on the prepared trial grant. The first writable
// open must preserve a hold, but a later open must not restore a spent one.
func TestPreparedPauseUpgrade(t *testing.T) {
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
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	_, err = db.Exec(`CREATE TABLE authority(singleton INTEGER PRIMARY KEY,manager_home TEXT,manager_id TEXT,decision TEXT,slots INTEGER,paused INTEGER)`)
	must(err)
	_, err = db.Exec(`INSERT INTO authority VALUES(1,?,?,'trial',1,1)`, manager.Home, manager.ID)
	must(err)
	must(db.Close())
	s, err := work.Open(p)
	must(err)
	if _, err = s.Take("T", "v"); !errors.Is(err, work.ErrPaused) {
		t.Fatalf("upgrade lost pause: %v", err)
	}
	must(s.Pause(manager, false))
	must(s.Close())
	s, err = work.Open(p)
	must(err)
	must(s.Close())
	v, err := work.Inspect(p)
	must(err)
	if v.Paused || !v.Authorized || v.Slots == nil || *v.Slots != 1 || v.Entry != nil {
		t.Fatal(v)
	}
}
