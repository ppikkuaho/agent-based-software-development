package execution

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/work"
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
	must(s.AuthorizePrepared(manager, "fixture", 1))
	must(s.Release(manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	must(s.Prepare(manager, work.Order{Stage: "s", Revision: "v", Ticket: "T", Title: "change", Goal: "fix", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}))
	a, err := s.Take("T", "v")
	must(err)
	target := work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker"}, Root: root, Base: "base"}
	must(s.Attach(target))
	return p, s, work.Outstanding{Attempt: a.Attempt, Target: &target}
}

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
	p, s, read := working(t, root)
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
	_, err = s.Record(work.Submission{Attempt: read.Attempt, Revision: "commit", Run: "run"}, "change")
	must(err)
	check(false)
}

// An implementer that stopped relies on being told of its background check,
// once, and one that has submitted must not be woken. The tests of reminders
// know no checks, and those of checks tell nobody.
func TestEndOfABackgroundCheckIsToldOnce(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a := working(t, root)
	for _, name := range []string{"a", "b"} {
		must(os.WriteFile(filepath.Join(root, name), nil, 0600))
	}
	for _, args := range []string{"init -q", "add a b", "-c user.name=t -c user.email=t commit -qm first"} {
		cmd := exec.Command("git", strings.Fields(args)...)
		cmd.Dir = root
		must(cmd.Run())
	}
	must(os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("*\n"), 0600))
	base, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	must(err)
	dir, err := p.Operations()
	must(err)
	// Neither the follower nor the implementer's next turn does anything here.
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	words := checkEnded
	t.Cleanup(func() { checkEnded = words })
	checkEnded = func(b development.Begun) string { return "TEST " + b.Run + " " + b.Outcome }

	checks := development.GoCheck{SDK: filepath.Join(root, "a"), Modules: filepath.Join(root, "b"), Runs: filepath.Join(dir, "runs")}
	begin := func() string {
		t.Helper()
		r, err := checks.Begin(development.Workspace{Root: root, Base: strings.TrimSpace(string(base))}, development.What{}, a.Number)
		must(err)
		return r.Run
	}
	end := func(run string) {
		t.Helper()
		data, err := json.Marshal(development.Result{Run: run, Outcome: "unavailable"})
		must(err)
		must(os.WriteFile(filepath.Join(dir, "runs", run, "result.json"), data, 0600))
	}
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended, 9)}
	said := func(want ...string) {
		t.Helper()
		for range 3 {
			must(w.attendTicket(a))
		}
		held, err := s.Pending(a.Target.Session)
		must(err)
		var got []string
		for _, m := range held {
			got = append(got, m.Text)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("told %q, want %q", got, want)
		}
	}
	must(os.WriteFile(lockPath(dir, "T"), nil, 0600)) // The implementer has stopped.
	first := begin()
	said()
	if !w.running["follow "+first] {
		t.Fatal("nobody follows the check")
	}
	end(first)
	must(s.Pause(p.Manager, true))
	said()
	must(s.Pause(p.Manager, false))
	notice := "TEST " + first + " unavailable"
	said(notice)
	held, err := s.Pending(a.Target.Session)
	must(err)
	must(s.Accept(a.Target.Session, []int64{held[0].ID}))
	said(reminder(a.Attempt)) // It stopped again.

	second := begin()
	end(second)
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "change")
	must(err)
	said(reminder(a.Attempt))
	if left, err := checks.Background(root, a.Number+1); err != nil || len(left) != 0 {
		t.Fatal("told when the ticket comes back", left, err)
	}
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
