package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func TestTwoClaimsForTheLastPlace(t *testing.T) {
	for _, other := range []string{"T", "U"} {
		t.Run("T versus "+other, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			manager := project.Session{Home: home, ID: "manager"}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
			must(err)
			open := func() *work.Store {
				s, err := work.Open(p)
				must(err)
				t.Cleanup(func() { s.Close() })
				return s
			}
			s := open()
			order, orders := worktest.Production(t, p, s, 1), map[string]string{}
			for _, id := range []string{"T", "U"} {
				orders[id] = order(id)
			}
			if _, err := s.Take("unknown", orders["T"]); !errors.Is(err, work.ErrAuthority) {
				t.Fatal("took what nobody ordered", err)
			}
			type result struct {
				a   work.Assignment
				err error
			}
			start := make(chan struct{})
			results := make(chan result, 2)
			for _, id := range []string{"T", other} {
				store := open()
				go func() { <-start; a, e := store.Take(id, orders[id]); results <- result{a, e} }()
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
			if _, err := s.Take(winner.a.Ticket, orders[winner.a.Ticket]); !errors.Is(err, work.ErrOwned) {
				t.Fatal("taken twice", err)
			}
			must(s.Pause(manager, true))
			if !errors.Is(s.MayRun(winner.a.Attempt), work.ErrPaused) {
				t.Fatal("wake despite pause")
			}
		})
	}
}
