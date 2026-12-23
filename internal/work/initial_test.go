package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestIndependentLaunches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "workspace"))
	must(err)
	open := func() *work.Store {
		t.Helper()
		s, err := work.Open(p)
		must(err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	must(s.AuthorizePrepared(manager, "trial", 1))
	if _, err = s.ReserveInitial(work.Entry{}, "other", home); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	brief, err := p.Retain("project assignment")
	must(err)
	e, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	stale := e
	stale.AssignmentRevision = "other"
	if _, err = s.ReserveInitial(stale, e.ArchitectureJob, home); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	if _, err = s.ReserveInitial(e, "other", home); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	must(s.Pause(manager, true))
	if _, err = s.ReserveInitial(e, e.CoordinatorJob, home); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(manager, false))
	type result struct {
		r   work.Reservation
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, handle := range []*work.Store{s, open()} {
		path := t.TempDir()
		go func() { <-start; r, err := handle.ReserveInitial(e, e.CoordinatorJob, path); results <- result{r, err} }()
	}
	close(start)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	must(win.err)
	if !errors.Is(lose.err, work.ErrReserved) {
		t.Fatal(lose)
	}
	// The winner has not reported a session. Reopening does not make the
	// coordinator eligible again, nor does it block the architecture job.
	restart := open()
	if _, err = restart.ReserveInitial(e, e.CoordinatorJob, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal(err)
	}
	first, err := restart.ReserveInitial(e, e.ArchitectureJob, t.TempDir())
	must(err)
	must(restart.NotStarted(first, "exec failed"))
	second, err := restart.ReserveInitial(e, e.ArchitectureJob, t.TempDir())
	must(err)
	architect := project.Session{Home: home, ID: "architect"}
	if restart.AttachInitial(first, architect) == nil || restart.NotStarted(first, "late") == nil || restart.AttachInitial(second, manager) == nil {
		t.Fatal("stale reservation or manager was accepted")
	}
	must(s.Pause(manager, true))
	must(restart.AttachInitial(second, architect))
	must(restart.AttachInitial(second, architect))
	coordinator := project.Session{Home: home, ID: "coordinator"}
	if s.NotStarted(second, "late") == nil || s.AttachInitial(second, coordinator) == nil || s.AttachInitial(win.r, architect) == nil {
		t.Fatal("replaced or shared an attached session")
	}
	must(s.AttachInitial(win.r, coordinator))
	v, err := work.Inspect(p)
	must(err)
	if !v.Paused || len(v.Launches) != 3 || v.Launches[0].Session == nil || *v.Launches[0].Session != coordinator || v.Launches[1].NotStarted != "exec failed" || v.Launches[2].Session == nil || *v.Launches[2].Session != architect || v.Launches[2].Attached == "" {
		t.Fatal(v.Launches)
	}
	must(s.Pause(manager, false))
	if jobs, err := s.EntryJobs(); err != nil || len(jobs) != 0 {
		t.Fatal("both roles have started", jobs, err)
	}
}
