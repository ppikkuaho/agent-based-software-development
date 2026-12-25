package storage_test

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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

// One can go on from a copy that was made while everybody worked, and nothing is
// missing in it.
func TestCopyMadeWhileActsGoOn(t *testing.T) {
	home, err := os.MkdirTemp("", "home") // short, for the path of the socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	s := open(t, home)
	defer s.Close()
	s.Folder("housekeeping")
	copied := []string{"projects.json", "agents/top.txt", "agents/crew/builder-1/cache/work.txt", "later/new/file"}
	left := []string{"machines/cache/go/made", "housekeeping/cache/made"}
	for _, name := range slices.Concat(copied, left) {
		path := filepath.Join(home, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(name), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	socket, err := net.Listen("unix", filepath.Join(home, "agents/crew/sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	work := t.TempDir()
	git("init", "-q", "-b", "main", work)
	git("-C", work, "commit", "-q", "--allow-empty", "-m", "one")
	git("clone", "-q", "--bare", work, filepath.Join(home, "projects/p.git"))

	var before number.N
	act(t, s, func(a *storage.Act) {
		before = a.Number()
		items.Put(a, before, item{"before"})
	})
	stop, stopped := make(chan bool), make(chan bool)
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				s.Act(func(a *storage.Act) error { runs.Put(a, a.Number(), "meanwhile"); return nil })
			}
		}
	}()
	to, alone := filepath.Join(home, "housekeeping/cache/copy"), t.TempDir()
	err = errors.Join(s.Copy(to), s.CopyRecords(filepath.Join(alone, "records.db")))
	close(stop)
	<-stopped
	if err != nil {
		t.Fatal(err)
	}

	for _, folder := range []string{to, alone} {
		c := open(t, folder)
		act(t, c, func(a *storage.Act) {
			if one, ok := items.Get(a, before); !ok || one.Text != "before" {
				t.Errorf("the record in the copy: %v, %v", one, ok)
			}
			if n := a.Number(); n <= before+100000 {
				t.Errorf("the copy gives %d, after %d in the home", n, before)
			}
		})
		c.Close()
	}
	act(t, s, func(a *storage.Act) {
		if n := a.Number(); n >= 100000 {
			t.Errorf("the home itself counts on at %d", n)
		}
	})
	for _, name := range copied {
		if text, err := os.ReadFile(filepath.Join(to, name)); err != nil || string(text) != name {
			t.Errorf("%s in the copy: %q, %v", name, text, err)
		}
	}
	for _, name := range []string{"machines/cache", "housekeeping/cache"} {
		if _, err := os.Stat(filepath.Join(to, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is in the copy: %v", name, err)
		}
	}
	git("-C", filepath.Join(to, "projects/p.git"), "fsck", "--connectivity-only")
	git("-C", filepath.Join(to, "projects/p.git"), "rev-parse", "--verify", "main^{commit}")
}
