//go:build go1.25

package execution

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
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
	_, err = s.Submit(work.Merge{Attempt: read.Attempt, Who: "worker", Revision: "commit"})
	must(err)
	check(false)
	_, err = s.Record(work.Submission{Attempt: read.Attempt, Revision: "commit", Run: "run"}, "change")
	must(err)
	check(false)
}

// An implementer that stopped relies on being told of its background check,
// once, and one that has submitted must not be woken. The tests of reminders
// know no checks, and those of checks tell nobody. A check that cannot be
// collected, and a stop after a check was told, must not leave the ticket in
// silence either, nor may a short failure cause a reminder.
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
	must(os.WriteFile(lockPath(dir, root), nil, 0600)) // The implementer has stopped.
	first := begin()
	said()
	if !w.running["follow "+first] {
		t.Fatal("nobody follows the check")
	}
	end(first)
	must(s.Pause(p.Manager, true))
	said()
	must(s.Pause(p.Manager, false))
	said("Your check of " + strings.TrimSpace(string(base)) + " has finished: unavailable. dev result " + first + " shows it.")
	held, err := s.Pending(a.Target.Session)
	must(err)
	must(s.Accept(a.Target.Session, []int64{held[0].ID}))
	said(reminder(a.Attempt)) // It stopped again.
	accept := func() {
		t.Helper()
		held, err := s.Pending(a.Target.Session)
		must(err)
		for _, m := range held {
			must(s.Accept(a.Target.Session, []int64{m.ID}))
		}
	}
	coordinator := func(want int) { // There is none, so the manager hears it.
		t.Helper()
		held, err := s.Pending(p.Manager)
		must(err)
		if len(held) != want {
			t.Fatalf("the coordinator was told %v, want %d", held, want)
		}
	}
	coordinator(0)
	accept()
	said()
	coordinator(1)

	// The pool answers nothing, so nobody knows whether it has the job.
	must(os.Mkdir(filepath.Join(root, "bin"), 0700))
	must(os.WriteFile(filepath.Join(root, "bin", "offload"), []byte("#!/bin/sh\necho no route >&2\nexit 1\n"), 0700))
	t.Setenv("PATH", filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	lost := begin()
	fail := func() {
		t.Helper()
		if _, err := checks.Follow(root, lost); err == nil {
			t.Fatal("collected")
		}
		r, err := checks.Result(lost)
		must(err)
		if r.Outcome != "unfinished" || !strings.Contains(r.State, "the pool's list cannot be read") {
			t.Fatal("dev result hides the error", r)
		}
	}
	_, err = s.Tell(a.Target.Session, "another notice", "text")
	must(err)
	accept()
	fail()
	fail()
	said()
	coordinator(1)
	file := filepath.Join(dir, "runs", lost, "failing.json")
	data, err := os.ReadFile(file)
	must(err)
	var kept map[string]any
	must(json.Unmarshal(data, &kept))
	kept["Since"] = time.Now().Add(-10 * time.Minute)
	data, err = json.Marshal(kept)
	must(err)
	must(os.WriteFile(file, data, 0600))
	fail()
	said() // Reminded before, and no news since: straight to the coordinator, who knows.
	coordinator(1)
	_, err = s.Send(p.Manager, a.Target.Session.ID, 0, "go on")
	must(err)
	accept()
	said(reminder(a.Attempt))
	accept()
	said()
	coordinator(2)
	end(lost)
	said("Your check of " + strings.TrimSpace(string(base)) + " has finished: unavailable. dev result " + lost + " shows it.")
	accept()
	said(reminder(a.Attempt)) // Once more, for this check.
	accept()
	said()
	coordinator(3)
	_, err = s.Tell(a.Target.Session, "yet another notice", "text")
	must(err)
	accept()
	said()
	coordinator(3)

	second := begin()
	end(second)
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "change")
	must(err)
	said()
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

// An agent whose process was stopped in its turn relies on another one,
// whatever it was doing, and everybody else on this not being repeated for
// ever: each turn costs a model's work. The tests of reminders know only agents
// that ended their turn.
func TestTurnCutOffIsTakenUpOnce(t *testing.T) {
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
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2") // The next turn does nothing here.
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	worker := a.Target.Session
	state := filepath.Join(root, "sessions", worker.ID, ".state")
	must(os.MkdirAll(state, 0700))
	must(os.WriteFile(lockPath(dir, root), nil, 0600))
	must(remember(dir, lockPath(dir, root), sessions.Headless{Home: root, Directory: root}, worker))
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
	// look says what each was told since the last one, and takes it.
	look := func(name string, agent, coordinator int) {
		t.Helper()
		for range 3 {
			must(w.resumeCut())
			must(w.attendTicket(a)) // A reminder would be a second word on the same stop.
		}
		for to, want := range map[project.Session]int{worker: agent, p.Manager: coordinator} { // There is no coordinator.
			held, err := s.Pending(to)
			must(err)
			if len(held) != want {
				t.Fatalf("%s: %s was told %v, want %d", name, to.ID, held, want)
			}
			for _, m := range held {
				if to == worker && m.Text != "Your process was stopped in the middle of your turn. Go on where you were." {
					t.Fatal(name, m.Text)
				}
				must(s.Accept(to, []int64{m.ID}))
			}
		}
	}
	busy, err := lockJob(lockPath(dir, root), work.ErrOwned)
	must(err)
	look("still at work", 0, 0)
	must(busy.Close())
	look("cut off before the first answer", 1, 0)
	must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"running"}`), 0600))
	look("cut off again", 0, 1)
	look("nobody has decided", 0, 0)
	m, err := s.Send(p.Manager, worker.ID, 0, "go on")
	must(err)
	must(s.Accept(worker, []int64{m.ID}))
	must(s.Pause(p.Manager, true))
	look("cut off after an answer, during a pause", 0, 0)
	must(s.Pause(p.Manager, false))
	look("after the pause", 1, 0)
	m, err = s.Send(p.Manager, worker.ID, 0, "go on")
	must(err)
	must(s.Accept(worker, []int64{m.ID}))
	must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "not needed"}, false))
	look("withdrawn", 0, 0)
}
