package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A look can take seconds, for example while it hands a change to the queue.
// A worker that submits and ends its turn meanwhile has not stopped early, and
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
	t.Setenv("HOME", root)
	must(os.Mkdir(filepath.Join(root, "project"), 0700))
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	must(s.AuthorizePrepared(manager, "fixture", 1))
	must(s.Release(manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	must(s.Prepare(manager, work.Order{Stage: "s", Revision: "v", Ticket: "T", Title: "change", Goal: "fix", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}))
	a, err := s.Take("T", "v")
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker"}, Root: root, Base: "base"}))
	read := work.Outstanding{Attempt: a.Attempt}
	dir, err := p.Operations()
	must(err)
	lock, err := lockJob(lockPath(dir, "T"), work.ErrOwned)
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
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "change")
	must(err)
	check(false)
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
		w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
		w.checked = time.Now().Add(3*time.Second - regular) // The next check is near.
		done := make(chan error, 1)
		go func() {
			_, err := w.run(commits)
			done <- err
		}()
		select {
		case err = <-done:
			must(err)
		case <-time.After(30 * time.Second):
			t.Fatal(c.name, "still watching")
		}
		data, err := os.ReadFile(calls)
		must(err)
		if n := strings.Count(string(data), "\n"); n != c.starts {
			t.Fatal(c.name, "starts", n, "want", c.starts)
		}
	}
}
