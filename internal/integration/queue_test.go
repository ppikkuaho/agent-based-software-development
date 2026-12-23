package integration_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/work"
)

// Landing starts by itself, so a passing failure of the queue client is an
// ordinary event. It must neither strand the ticket nor be guessed about: what
// never reached the queue is offered again, what it refused can be corrected,
// and what may have reached it is never offered twice.
func TestFailedOfferIsRepeatedOnlyWhenNothingWasOffered(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	checkout, authority := filepath.Join(root, "project"), filepath.Join(root, "authority.git")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", checkout, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	must(exec.Command("git", "init", "-q", "--bare", "-b", "main", authority).Run())
	must(exec.Command("git", "init", "-q", "-b", "main", checkout).Run())
	q := integration.Queue{Checkout: checkout, Authority: authority, State: filepath.Join(root, "queue"), Gate: filepath.Join(root, "gate"), Checks: development.GoCheck{SDK: "/sdk", Modules: "/modules", Runs: root}}
	must(os.WriteFile(filepath.Join(checkout, "landing.toml"), []byte(q.Policy()), 0600))
	git("remote", "add", "origin", authority)
	git("add", "landing.toml")
	git("commit", "-qm", "policy")
	git("push", "-q", "origin", "main")
	git("commit", "-q", "--allow-empty", "-m", "change")
	candidate := git("rev-parse", "HEAD")

	bin := filepath.Join(root, "bin")
	must(os.Mkdir(bin, 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	client := func(script string) {
		must(os.WriteFile(filepath.Join(bin, "landing"), []byte("#!/bin/sh\ntest \"$2\" = --help && exit 0\necho offered >> "+root+"/offers\n"+script+"\n"), 0700))
	}
	offers := func() int {
		data, _ := os.ReadFile(filepath.Join(root, "offers"))
		return strings.Count(string(data), "offered")
	}
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", checkout)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	must(s.AuthorizePrepared(manager, "fixture", 4))
	must(s.Release(manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	submit := func(ticket string) work.Attempt {
		t.Helper()
		must(s.Prepare(manager, work.Order{Stage: "s", Revision: "v", Ticket: ticket, Title: "change", Goal: "fix", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}))
		a, err := s.Take(ticket, "v")
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker-" + ticket}, Root: root, Base: "base"}))
		_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: candidate, Run: "run"}, "change")
		must(err)
		return a.Attempt
	}

	broken := submit("broken")
	client("echo 'cannot lock ref' >&2; exit 2")
	if err = q.Land(s, broken); err == nil || !strings.Contains(err.Error(), "cannot lock ref") {
		t.Fatal(err)
	}
	if _, err = s.Landing(broken); !errors.Is(err, work.ErrNotQueued) {
		t.Fatal("an offer that never happened stays reserved", err)
	}
	client(`echo '{}' > /dev/null; echo id-1; git push -q origin "$5:refs/queue/$4/id-1"`)
	must(q.Land(s, broken))
	if l, err := s.Landing(broken); err != nil || l.Observation != nil || offers() != 2 {
		t.Fatal("the second offer did not reach the queue", l.Observation, err, offers())
	}

	refused := submit("refused")
	client("echo 'refused: a test file is outside every suite' >&2; exit 1")
	must(q.Land(s, refused))
	l, err := s.Landing(refused)
	must(err)
	if l.Observation == nil || l.Observation.Failure != "refused" || !strings.Contains(l.Observation.Evidence, "outside every suite") {
		t.Fatal(l.Observation)
	}
	if _, err = s.Correct(manager, refused, "name the suite"); err != nil {
		t.Fatal("a refusal cannot be corrected", err)
	}

	// The queue took it, but the machine pool did not take the check. Nothing
	// was published. In GUI 2's own project it counted as unconfirmed, which
	// nobody can act on, and the ticket would have stood still for good.
	unchecked := submit("unchecked")
	must(os.MkdirAll(q.State, 0700))
	client(`echo id-2; printf '{"id":"id-2","stream":"%s","candidate":"%s","kind":"code","outcome":"refused","reason":"infrastructure: gate exited 2","tested":"x","item":"item-1","merge":null}\n' "$4" "$5" >> ` + q.State + "/results.jsonl")
	must(q.Land(s, unchecked))
	l, err = s.Landing(unchecked)
	must(err)
	if l.Observation == nil || l.Observation.Failure != "refused" || !strings.Contains(l.Observation.Evidence, "gate exited 2") {
		t.Fatal("a check that could not run cannot be acted on", l.Observation)
	}
	if _, err = s.Correct(manager, unchecked, "the pool had no room"); err != nil {
		t.Fatal(err)
	}

	killed := submit("killed")
	client("kill -9 $$")
	before := offers()
	for range 2 {
		if err = q.Land(s, killed); !errors.Is(err, integration.ErrPending) {
			t.Fatal(err)
		}
	}
	if offers() != before+1 {
		t.Fatal("offered again without knowing", offers()-before)
	}
}
