package storage_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"core/number"
	"core/storage"
)

type item struct{ Text string }

var (
	items = storage.Of[item]("tracker", "item")
	runs  = storage.Of[string]("machines", "run")
)

func open(t *testing.T, folder string) *storage.Store {
	t.Helper()
	s, err := storage.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func act(t *testing.T, s *storage.Store, do func(a *storage.Act)) {
	t.Helper()
	if err := s.Act(func(a *storage.Act) error { do(a); return nil }); err != nil {
		t.Fatal(err)
	}
}

// An act is recorded whole or not at all.
func TestActThatFailsLeavesNothing(t *testing.T) {
	s := open(t, t.TempDir())
	defer s.Close()
	ran := make(chan string, 2)
	refused := errors.New("refused")
	err := s.Act(func(a *storage.Act) error {
		items.Put(a, 1, item{"one"})
		runs.Put(a, 1, "one")
		a.After(func() { ran <- "the act that failed" })
		return refused
	})
	if err != refused {
		t.Errorf("the caller got %v, not the error of its act", err)
	}
	act(t, s, func(a *storage.Act) {
		if i, r := items.All(a), runs.All(a); len(i)+len(r) != 0 {
			t.Errorf("the act that failed left %v and %v", i, r)
		}
		a.After(func() { ran <- "the act that was recorded" })
	})
	if who := <-ran; who != "the act that was recorded" {
		t.Errorf("After ran of %s", who)
	}
	select {
	case who := <-ran:
		t.Errorf("After ran also of %s", who)
	case <-time.After(50 * time.Millisecond):
	}
}

// Nothing gets lost when the program ends and starts again.
func TestRecordsAreThereAfterRestart(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	var before []number.N
	act(t, s, func(a *storage.Act) {
		before = append(before, a.Number(), a.Number())
		items.Put(a, before[0], item{"old"})
		items.Put(a, before[1], item{"young"})
	})
	act(t, s, func(a *storage.Act) { items.Put(a, before[0], item{"old, changed"}) })
	s.Close()

	s = open(t, folder)
	defer s.Close()
	act(t, s, func(a *storage.Act) {
		if all := items.All(a); !slices.Equal(all, []item{{"old, changed"}, {"young"}}) {
			t.Errorf("All after the restart: %v", all)
		}
		if one, ok := items.Get(a, before[1]); !ok || one.Text != "young" {
			t.Errorf("Get after the restart: %v, %v", one, ok)
		}
		if n := a.Number(); before[0] >= before[1] || n <= before[1] {
			t.Errorf("Number gave %v, and %d after the restart", before, n)
		}
	})
}

// Two programs never share the records.
func TestSecondOpenWaitsForClose(t *testing.T) {
	folder := t.TempDir()
	first := open(t, folder)
	opened := make(chan error, 1)
	go func() {
		second, err := storage.Open(folder)
		if err == nil {
			second.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		t.Fatalf("the second Open did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	first.Close()
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
}
