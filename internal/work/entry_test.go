package work_test

import (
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
	req := work.Production{AssignmentRevision: "r1", VerificationRef: "comparison", AuthorizationRef: "normal"}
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
}
