//go:build go1.25

package execution

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// working is a project with one ticket, whose worker has the worktree root.
func working(t *testing.T, root string) (project.Project, *work.Store, work.Outstanding) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", root)
	must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	t.Cleanup(func() { s.Close() })
	a, err := s.Take("T", worktest.Production(t, p, s, 1)("T"))
	must(err)
	target := work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker"}, Root: root, Base: "base"}
	must(s.Attach(target))
	return p, s, work.Outstanding{Attempt: a.Attempt, Target: &target}
}

// A worker that submits and ends its turn during a look has not stopped early, and
// must not be told so because the look had read its ticket before.
func TestFinishedWorkerIsNotIdle(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, read := working(t, root)
	dir, err := p.Operations()
	must(err)
	lock, err := lockJob(lockPath(dir, root), work.ErrOwned)
	must(err)
	check := func(want bool) {
		t.Helper()
		if got, err := idle(s, dir, read); err != nil || got != want {
			t.Fatal("idle", got, "want", want, err)
		}
	}
	check(false)
	must(lock.Close())
	check(true)
	// Nor is it reminded while its change waits for main.
	change, err := s.Submit(work.Merge{Attempt: read.Attempt, Who: "worker", Revision: "commit"})
	must(err)
	check(false)
	must(s.NoteJoined(*change, "main"))
	must(s.RecordMerge(*change, work.MergeAnswer{Outcome: work.Merged, Commit: "commit", Main: "main"}, "base", "evidence"))
	check(false)
}

// An agent that stops too early leaves its work undone, and nobody else sees it.
// It is reminded once, then the coordinator decides. Reminding it again without
// news would go on for ever. No other test has an agent that stops twice.
func TestStoppedAgentIsRemindedOnceForEachMessage(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a := working(t, root)
	dir, err := p.Operations()
	must(err)
	// Its next turn does nothing here.
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	must(os.WriteFile(lockPath(dir, root), nil, 0600))
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended, 9)}
	stops := func(told []string, coordinator int) { // There is none, so the manager hears it.
		t.Helper()
		for range 3 {
			must(w.attendTicket(a))
		}
		held, err := s.Pending(a.Target.Session)
		must(err)
		var got []string
		for _, m := range held {
			got = append(got, m.Text)
			must(s.Accept(a.Target.Session, []int64{m.ID}))
		}
		up, err := s.Pending(p.Manager)
		must(err)
		if !slices.Equal(got, told) || len(up) != coordinator {
			t.Fatalf("told %q, want %q; the coordinator %v, want %d", got, told, up, coordinator)
		}
	}
	stops([]string{reminder(a.Attempt)}, 0)
	stops(nil, 1)
	_, err = s.Tell(a.Target.Session, "a notice", "text")
	must(err)
	stops([]string{"text"}, 1)
	stops(nil, 1)
	_, err = s.Send(p.Manager, a.Target.Session.ID, 0, "go on")
	must(err)
	held, err := s.Pending(a.Target.Session)
	must(err)
	must(s.Accept(a.Target.Session, []int64{held[0].ID}))
	stops([]string{reminder(a.Attempt)}, 1)
	stops(nil, 2)
}

// In a quiet project nothing else brings the watcher back to a refused start,
// and nobody is told of one. A failed start is told and must not keep the
// watcher: each try can leave a checkout.
func TestRefusedStartIsTriedAgainInAQuietProject(t *testing.T) {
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
	_, err = s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	dir, err := p.Operations()
	must(err)
	// A claim that comes too late is a refusal, and ends its process in order.
	must(Runner{Project: p}.Job("no longer due", nil))

	// The watcher runs the gui2 beside its own program. This one starts nothing.
	self, err := os.Executable()
	must(err)
	command, calls := filepath.Join(filepath.Dir(self), "gui2"), filepath.Join(root, "calls")
	t.Cleanup(func() { os.Remove(command) })
	commits, err := s.Commits()
	must(err)
	for _, c := range []struct {
		name, script string
		starts       int // of the architect and the coordinator
	}{
		{"refused, then failed", `grep -q "$3" "$HOME/calls"; again=$?; echo "$3" >> "$HOME/calls"; test $again != 0`, 4},
		{"failed", `echo "$3" >> "$HOME/calls"; exit 1`, 2},
	} {
		must(os.WriteFile(command, []byte("#!/bin/sh\n"+c.script+"\n"), 0700))
		must(os.WriteFile(calls, nil, 0600))
		// In this bubble the clock jumps ahead whenever everybody only waits for
		// a time. While a gui2 it started runs, it stands still.
		synctest.Test(t, func(t *testing.T) {
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
			done := make(chan error, 1)
			go func() {
				_, err := w.run(commits)
				done <- err
			}()
			select {
			case err := <-done:
				must(err)
			case <-time.After(5 * regular):
				t.Fatal(c.name, "still watching")
			}
		})
		data, err := os.ReadFile(calls)
		must(err)
		if n := strings.Count(string(data), "\n"); n != c.starts {
			t.Fatal(c.name, "starts", n, "want", c.starts)
		}
	}
}
