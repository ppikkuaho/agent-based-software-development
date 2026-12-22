package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestPreparedDependenciesWithoutPlanner(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := work.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.AuthorizePrepared(manager, "fixture", 1); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"A", "B"} {
		if err = s.Release(manager, work.Release{Stage: stage, Revision: "v", Review: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	prepare := func(ticket, stage string, deps []string, waits ...work.StageRef) error {
		return s.Prepare(manager, work.Order{Ticket: ticket, Stage: stage, Revision: "v", Title: "title", Goal: "goal", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "check", Requires: deps, RequiresStages: waits})
	}
	if err = prepare("self", "A", []string{"self"}); err == nil {
		t.Error("accepted self-dependency")
	}
	if err = prepare("T", "A", []string{"U"}); err != nil {
		t.Fatal("forward reference", err)
	}
	if err = prepare("U", "B", []string{"T"}); err == nil {
		t.Fatal("accepted mutual dependency")
	}
	if err = prepare("U", "B", nil, work.StageRef{Stage: "A", Revision: "v"}); err == nil {
		t.Fatal("accepted cycle through stage acceptance")
	}
	if err = prepare("U", "B", nil); err != nil {
		t.Fatal("cycle left a partial order", err)
	}
	if _, err = s.Take("U", "v"); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedAdmission(t *testing.T) {
	for _, other := range []string{"T", "U"} {
		t.Run("T versus "+other, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			manager := project.Session{Home: home, ID: "manager"}
			p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
			if err != nil {
				t.Fatal(err)
			}
			open := func() *work.Store {
				s, err := work.Open(p)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.Close() })
				return s
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			s := open()
			refused := func(id, revision string, why error) {
				t.Helper()
				if _, err := s.Take(id, revision); !errors.Is(err, why) {
					t.Fatalf("take %s: %v, want %v", id, err, why)
				}
			}
			refused("T", "v1", work.ErrAuthority)
			if !errors.Is(s.AuthorizePrepared(project.Session{Home: home, ID: "other"}, "fixture", 1), work.ErrAuthority) {
				t.Fatal("wrong manager")
			}
			must(s.AuthorizePrepared(manager, "fixture", 1))
			if !errors.Is(s.AuthorizePrepared(manager, "fixture", 2), work.ErrChanged) {
				t.Fatal("changed allowance")
			}
			r := work.Release{Stage: "S", Revision: "v1", Review: "fixture review"}
			must(s.Release(manager, r))
			o := work.Order{Stage: "S", Ticket: "T", Revision: "v1", Title: "title", Goal: "goal", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "check"}
			must(s.Prepare(manager, o))
			must(s.Release(manager, work.Release{Stage: "S", Revision: "v2", Review: "review v2", Previous: "v1"}))
			must(s.Release(manager, r))
			refused("T", "v1", work.ErrStale)
			o.Revision = "v2"
			must(s.Prepare(manager, o))
			refused("T", "v1", work.ErrStale)
			o.Ticket = "U"
			must(s.Prepare(manager, o))
			o.Ticket = "V"
			o.Requires = []string{"T"}
			must(s.Prepare(manager, o))
			refused("V", "v2", work.ErrDependency)
			must(s.Pause(manager, true))
			refused("T", "v2", work.ErrPaused)
			must(s.Pause(manager, false))
			type result struct {
				a   work.Assignment
				err error
			}
			start := make(chan struct{})
			results := make(chan result, 2)
			for _, id := range []string{"T", other} {
				store := open()
				go func() { <-start; a, e := store.Take(id, "v2"); results <- result{a, e} }()
			}
			close(start)
			winner, loser := <-results, <-results
			if winner.err != nil {
				winner, loser = loser, winner
			}
			must(winner.err)
			want := work.ErrCapacity
			if other == "T" {
				want = work.ErrOwned
			}
			if !errors.Is(loser.err, want) {
				t.Fatalf("loser: %v; want %v", loser.err, want)
			}
			s = open()
			must(s.MayRun(winner.a.Attempt))
			refused(winner.a.Ticket, "v2", work.ErrOwned)
			must(s.Pause(manager, true))
			if !errors.Is(s.MayRun(winner.a.Attempt), work.ErrPaused) {
				t.Fatal("wake despite pause")
			}
		})
	}
}
