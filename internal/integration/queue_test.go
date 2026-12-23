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

// queueFixture is a project whose policy is on main, with a stand-in for the
// queue's client and a manager who has released one stage.
type queueFixture struct {
	*testing.T
	root    string
	q       integration.Queue
	s       *work.Store
	manager project.Session
}

func (f queueFixture) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f queueFixture) git(args ...string) string {
	f.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.q.Checkout, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.Fatal(args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// commit puts text into a file of the project folder and commits it there.
func (f queueFixture) commit(name, text string) string {
	f.Helper()
	f.must(os.WriteFile(filepath.Join(f.q.Checkout, name), []byte(text), 0600))
	f.git("add", name)
	f.git("commit", "-qm", name)
	return f.git("rev-parse", "HEAD")
}

func (f queueFixture) client(script string) {
	f.Helper()
	f.must(os.WriteFile(filepath.Join(f.root, "bin", "landing"), []byte("#!/bin/sh\ntest \"$2\" = --help && exit 0\necho offered >> "+f.root+"/offers\n"+script+"\n"), 0700))
}

func (f queueFixture) offers() int {
	data, _ := os.ReadFile(filepath.Join(f.root, "offers"))
	return strings.Count(string(data), "offered")
}

func (f queueFixture) submit(ticket, revision string) work.Attempt {
	f.Helper()
	f.must(f.s.Prepare(f.manager, work.Order{Stage: "s", Revision: "v", Ticket: ticket, Title: "change", Goal: "fix", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}))
	a, err := f.s.Take(ticket, "v")
	f.must(err)
	f.must(f.s.Attach(work.Target{Attempt: a.Attempt, Session: project.Session{Home: f.root, ID: "worker-" + ticket}, Root: f.root, Base: "base"}))
	_, err = f.s.Record(work.Submission{Attempt: a.Attempt, Revision: revision, Run: "run"}, "change")
	f.must(err)
	return a.Attempt
}

func newQueue(t *testing.T) queueFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	checkout, authority := filepath.Join(root, "project"), filepath.Join(root, "authority.git")
	f := queueFixture{T: t, root: root, manager: project.Session{Home: root, ID: "manager"}, q: integration.Queue{
		Checkout: checkout, Authority: authority, State: filepath.Join(root, "queue"), Gate: filepath.Join(root, "gate"),
		Checks: development.GoCheck{SDK: "/sdk", Modules: "/modules", Runs: root}}}
	f.must(exec.Command("git", "init", "-q", "--bare", "-b", "main", authority).Run())
	f.must(exec.Command("git", "init", "-q", "-b", "main", checkout).Run())
	f.git("remote", "add", "origin", authority)
	f.commit("landing.toml", f.q.Policy())
	f.git("push", "-q", "origin", "main")

	bin := filepath.Join(root, "bin")
	f.must(os.Mkdir(bin, 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	p, err := project.Establish(f.manager, "test", checkout)
	f.must(err)
	f.s, err = work.Open(p)
	f.must(err)
	t.Cleanup(func() { f.s.Close() })
	f.must(f.s.AuthorizePrepared(f.manager, "fixture", 4))
	f.must(f.s.Release(f.manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	return f
}

// Landing starts by itself, so a passing failure of the queue client is an
// ordinary event. It must neither strand the ticket nor be guessed about: what
// never reached the queue is offered again, what it refused can be corrected,
// and what may have reached it is never offered twice.
func TestFailedOfferIsRepeatedOnlyWhenNothingWasOffered(t *testing.T) {
	f := newQueue(t)
	must, client, offers, q, s, manager := f.must, f.client, f.offers, f.q, f.s, f.manager
	candidate := f.commit("change", "change")
	submit := func(ticket string) work.Attempt { return f.submit(ticket, candidate) }

	broken := submit("broken")
	client("echo 'cannot lock ref' >&2; exit 2")
	err := q.Land(s, broken)
	if err == nil || !strings.Contains(err.Error(), "cannot lock ref") {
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

// The policy is replaced from outside while tickets are open. Those that began
// under the old text, or took the new one from main, must still land. A ticket
// must never bring a policy of its own, not even a text that is valid.
func TestReplacedPolicyStopsOnlyTicketsThatChangeIt(t *testing.T) {
	f := newQueue(t)
	replaced := f.q.Policy()
	// The text of a project set up before the policy had any [collection].
	earlier, _, _ := strings.Cut(replaced, "[collection]")
	f.commit("landing.toml", earlier)
	f.git("push", "-q", "origin", "main")

	f.git("checkout", "-qb", "older")
	older := f.commit("older", "change")
	f.git("checkout", "-q", "main")
	f.commit("landing.toml", replaced)
	f.git("push", "-q", "origin", "main")
	f.git("checkout", "-q", "older")
	f.git("merge", "-q", "--no-edit", "main")
	merged := f.git("rev-parse", "HEAD")
	f.git("checkout", "-qb", "changing", "main")
	changing := f.commit("landing.toml", earlier)
	f.git("checkout", "-q", "main")

	f.client(`echo id; git push -q origin "$5:refs/queue/$4/id"`)
	for ticket, revision := range map[string]string{"older": older, "merged": merged} {
		if err := f.q.Land(f.s, f.submit(ticket, revision)); err != nil {
			t.Fatal(ticket, err)
		}
	}
	if f.offers() != 2 {
		t.Fatal("not offered", f.offers())
	}
	if err := f.q.Land(f.s, f.submit("changing", changing)); err == nil || !strings.Contains(err.Error(), "cannot change landing.toml") || f.offers() != 2 {
		t.Fatal("a ticket brought its own policy", err, f.offers())
	}
}
