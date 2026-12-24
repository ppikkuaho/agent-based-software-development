package merging_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// fixture is a project whose check fails while the file "bad" exists.
type fixture struct {
	*testing.T
	root, workspace, authority string
	s                          *work.Store
	order                      func(string) string
}

func (f fixture) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f fixture) git(dir string, args ...string) string {
	f.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.Fatal(args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// commit makes a commit beside main that adds one file.
func (f fixture) commit(name string) string {
	f.Helper()
	f.git(f.workspace, "checkout", "-q", "--detach", "start")
	f.must(os.WriteFile(filepath.Join(f.workspace, name), []byte(name), 0600))
	f.git(f.workspace, "add", name)
	f.git(f.workspace, "commit", "-qm", name)
	return f.git(f.workspace, "rev-parse", "HEAD")
}

func (f fixture) submit(ticket, revision string) *work.Merge {
	f.Helper()
	a, err := f.s.Take(ticket, f.order(ticket))
	f.must(err)
	f.must(f.s.Attach(work.Target{Attempt: a.Attempt, Session: project.Session{Home: f.root, ID: "worker-" + ticket}, Root: f.root, Base: "base"}))
	m, err := f.s.Submit(work.Merge{Attempt: a.Attempt, Who: ticket, Revision: revision, Report: work.Report{Changes: ticket}})
	f.must(err)
	return m
}

// merge runs gui2 merge as a process of its own, and says whether it was killed
// where the stand-in for git was told to.
func (f fixture) merge(killed string) bool {
	f.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMergeProcess$")
	cmd.Env = append(os.Environ(), "MERGE="+f.workspace, "KILL="+killed, "PATH="+filepath.Join(f.root, "bin")+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState.ExitCode() != -1 {
		f.Fatal(err, string(out))
	}
	return err != nil
}

func TestMergeProcess(t *testing.T) {
	workspace := os.Getenv("MERGE")
	if workspace == "" {
		t.Skip("a process of the other tests")
	}
	root := filepath.Dir(workspace)
	p, err := project.Open(workspace)
	if err != nil {
		t.Fatal(err)
	}
	s, err := work.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	m, err := merging.New(p, filepath.Join(root, "authority.git"), filepath.Join(root, "modules.tar.gz"), filepath.Join(root, "modules.tar.gz"), os.Getenv("PATH"), strings.Fields(os.Getenv("WORKERS")))
	if err == nil {
		err = m.Run(s)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	f := fixture{T: t, root: root, workspace: filepath.Join(root, "project"), authority: filepath.Join(root, "authority.git")}
	f.must(err)
	t.Setenv("HOME", root)
	f.git(root, "init", "-q", "--bare", "-b", "main", f.authority)
	f.git(root, "init", "-q", "-b", "main", f.workspace)
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"fast": {"no-bad": {"run": "test ! -e bad", "uses": ["bad", "a", "b", "c"]}, "needs-a": {"run": "test ! -e a || test -e b", "uses": ["a"]}}}`), 0600))
	f.git(f.workspace, "add", ".")
	f.git(f.workspace, "commit", "-qm", "start")
	f.git(f.workspace, "tag", "start")
	f.git(f.workspace, "push", "-q", f.authority, "start^{commit}:refs/heads/main")
	f.must(os.Mkdir(filepath.Join(root, "empty"), 0700))
	f.must(exec.Command("tar", "-czf", filepath.Join(root, "modules.tar.gz"), "-C", root, "empty").Run())
	real, err := exec.LookPath("git")
	f.must(err)
	f.must(os.Mkdir(filepath.Join(root, "bin"), 0700))
	// After the kill it must not answer: on a busy machine that is read first.
	f.must(os.WriteFile(filepath.Join(root, "bin", "git"), []byte(fmt.Sprintf(`#!/bin/sh
case "$KILL:$*" in
noted:"ls-tree --name-only"*|checked:update-ref*) kill -9 $PPID; sleep 9;;
moved:update-ref*) %[1]s "$@"; kill -9 $PPID; sleep 9;;
esac
exec %[1]s "$@"
`, real)), 0700))
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", f.workspace)
	f.must(err)
	f.s, err = work.Open(p)
	f.must(err)
	t.Cleanup(func() { f.s.Close() })
	f.order = worktest.Production(t, p, f.s, 9)
	return f
}

// Nothing reaches main unchecked: not a commit that fails its check, nor one
// whose check needs a file that it does not name, nor a push.
func TestNothingReachesMainUnchecked(t *testing.T) {
	f := newFixture(t)
	start := f.git(f.authority, "rev-parse", "main")
	for file, check := range map[string]string{"bad": "no-bad", "a": "needs-a"} {
		m := f.submit(file, f.commit(file))
		f.merge("")
		m, err := f.s.Merge(m.ID)
		f.must(err)
		if a := m.Answer; a == nil || a.Outcome != work.NotMerged || len(a.Failed) != 1 || a.Failed[0].Check != check {
			t.Fatalf("%s: %+v", file, a)
		}
		f.must(f.s.MayRun(m.Attempt)) // It is still its implementer's.
	}
	push := exec.Command("git", "push", "-q", f.authority, f.commit("c")+":refs/heads/main")
	push.Dir = f.workspace
	if out, err := push.CombinedOutput(); err == nil || !strings.Contains(string(out), "main moves only with") {
		t.Fatal("pushed", string(out))
	}
	if now := f.git(f.authority, "rev-parse", "main"); now != start {
		t.Fatal("main moved to", now)
	}
}

// While main is broken, a change learns what it still fails itself, and where
// main's output is. A change with just the files that fail on main gets that.
func TestBrokenMainDoesNotHideTheOwnFailure(t *testing.T) {
	f := newFixture(t)
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"fast": {"faults": {"run": "for f in one two; do test ! -e $f || { echo FAULT $f; exit 1; }; done", "uses": ["one", "two"]}}}`), 0600))
	for _, name := range []string{"one", "two"} {
		f.must(os.WriteFile(filepath.Join(f.workspace, name), nil, 0600))
	}
	f.git(f.workspace, "add", ".")
	f.git(f.workspace, "commit", "-qm", "two faults")
	f.git(f.workspace, "tag", "-f", "start")
	f.git(f.workspace, "push", "-q", f.authority, "start^{commit}:refs/heads/main")
	f.git(f.workspace, "rm", "-q", "one")
	f.git(f.workspace, "commit", "-qm", "repair one")
	repair := f.submit("repair", f.git(f.workspace, "rev-parse", "HEAD"))
	other := f.submit("other", f.commit("other"))
	f.merge("")
	for _, c := range []struct {
		m           *work.Merge
		fault, file string
	}{{repair, "FAULT two", "faults.log"}, {other, "FAULT one", "faults.main.log"}} {
		m, err := f.s.Merge(c.m.ID)
		f.must(err)
		a := m.Answer
		if a == nil || a.Outcome != work.StillWaits || len(a.Failed) != 1 || !strings.HasPrefix(a.Failed[0].Last, c.fault) ||
			filepath.Base(a.Failed[0].Output) != c.file || !strings.Contains(a.Reason, "/faults.main.log") {
			t.Errorf("%s: %+v", m.Ticket, a)
		}
	}
}

// A pass counts only for where the check can run: a change of on alone has that
// check run again, and no other.
func TestPassIsForWhereTheCheckRuns(t *testing.T) {
	f := newFixture(t)
	f.submit("first", f.commit("first"))
	f.merge("")
	f.git(f.workspace, "checkout", "-q", "--detach", "start")
	file := filepath.Join(f.workspace, "pipeline.json")
	text, err := os.ReadFile(file)
	f.must(err)
	f.must(os.WriteFile(file, []byte(strings.Replace(string(text), `"no-bad": {`, `"no-bad": {"on": "mac", `, 1)), 0600))
	f.git(f.workspace, "commit", "-qam", "on")
	m := f.submit("on", f.git(f.workspace, "rev-parse", "HEAD"))
	f.merge("")
	m, err = f.s.Merge(m.ID)
	f.must(err)
	if a := m.Answer; a == nil || a.Outcome != work.Merged || len(a.Seconds) != 1 || a.Seconds["no-bad"] == 0 {
		t.Fatalf("%+v", a)
	}
}

// A merge that is killed neither loses the change nor puts it in twice, and
// meanwhile nobody can take the ticket away.
func TestKilledMergeIsFinishedByTheNext(t *testing.T) {
	f := newFixture(t)
	manager := project.Session{Home: f.root, ID: "manager"}
	for _, moment := range []string{"noted", "checked", "moved"} {
		m := f.submit(moment, f.commit(moment))
		if !f.merge(moment) {
			t.Fatal("not killed when it had", moment)
		}
		if err := f.s.End(manager, work.Ended{Ticket: moment, Reason: "too late"}, false); err == nil {
			t.Fatal("withdrawn during its merge")
		}
		f.merge("")
		m, err := f.s.Merge(m.ID)
		f.must(err)
		if m.Answer == nil || m.Answer.Outcome != work.Merged {
			t.Fatalf("%s: %+v", moment, m.Answer)
		}
		parents := f.git(f.authority, "log", "--first-parent", "--format=%P", "main")
		if tip := f.git(f.authority, "rev-parse", "main"); m.Answer.Main != tip || strings.Count(parents, m.Revision) != 1 {
			t.Fatal(moment, "main", tip, "the answer", m.Answer.Main, "parents", parents)
		}
		r, err := f.s.Receipt(m.Attempt)
		f.must(err)
		if r == nil || r.Report != m.Report {
			t.Fatalf("%s: the report is lost: %+v", moment, r)
		}
		// What its reviewer is told, and what it is told of a version without a check.
		merger := merging.Merger{Dir: filepath.Join(f.root, "merging")}
		if c := merger.MergeCheck(f.s, m.Answer.Main); c.Outcome != "pass" || filepath.Base(c.Run) != fmt.Sprint(m.ID) {
			t.Fatalf("%s: %+v", moment, c)
		}
		if c := merger.MergeCheck(f.s, m.Revision); c.Outcome != "missing" || c.Run != "" {
			t.Fatalf("%s: %+v", moment, c)
		}
		if open, err := f.s.Unfinished(); err != nil || len(open) != 0 {
			t.Fatal("the ticket is not complete", open, err)
		}
	}
}

// A lost place never refuses a change: whatever ends without the status of a
// check says nothing about it, and the next place does it. The time limit is no
// verdict either.
func TestLostPlaceNeverRefuses(t *testing.T) {
	f := newFixture(t)
	t.Setenv("WORKERS", "any")
	p, err := project.Open(f.workspace)
	f.must(err)
	dir, err := p.Operations()
	f.must(err)
	f.must(os.MkdirAll(filepath.Join(dir, "merging"), 0700))
	f.must(os.WriteFile(filepath.Join(dir, "merging", "worker-0.log"), []byte("worker: machine /job /kept\n"), 0600))
	for name, lost := range map[string]string{
		"never-there":   "exit 255",
		"unwilling":     "exit 1",
		"in-the-middle": `echo; cat >/dev/null; echo; echo partial; exit 1`,
		"cut-off":       `echo; cat >/dev/null; echo; kill -9 $$`,
		"too-late":      `echo; cat >/dev/null; echo; exit 43`,
		"no-status":     `echo; cat >/dev/null; echo done`,
	} {
		asked := filepath.Join(f.root, "asked-"+name)
		f.must(os.WriteFile(filepath.Join(f.root, "bin", "ssh"), []byte("#!/bin/sh\ntouch "+asked+"\n"+lost+"\n"), 0700))
		f.must(os.RemoveAll(filepath.Join(dir, "merging", "passes")))
		m := f.submit(name, f.commit(name))
		f.merge("")
		m, err := f.s.Merge(m.ID)
		f.must(err)
		if m.Answer == nil || m.Answer.Outcome != work.Merged {
			t.Errorf("%s: %+v", name, m.Answer)
		}
		if _, err = os.Stat(asked); err != nil {
			t.Error("the worker was not asked:", err)
		}
	}
}

// Without the archives only this Mac has a Go. A worker would refuse every
// change of a project that needs no pipeline.json.
func TestGoWithoutArchivesRunsOnThisMac(t *testing.T) {
	f := newFixture(t)
	f.git(f.workspace, "rm", "-q", "pipeline.json")
	f.must(os.WriteFile(filepath.Join(f.workspace, "go.mod"), []byte("module fixture\n"), 0600))
	f.must(os.WriteFile(filepath.Join(f.workspace, "fixture.go"), []byte("package fixture\n"), 0600))
	f.git(f.workspace, "add", ".")
	f.git(f.workspace, "commit", "-qm", "go")
	p, err := project.Open(f.workspace)
	f.must(err)
	m, err := merging.New(p, f.authority, "", "", os.Getenv("PATH"), []string{"any"})
	f.must(err)
	f.must(os.MkdirAll(m.Dir, 0700))
	f.must(os.WriteFile(filepath.Join(m.Dir, "worker-0.log"), []byte("worker: machine /job /kept\n"), 0600))
	f.must(os.WriteFile(filepath.Join(f.root, "bin", "ssh"), []byte("#!/bin/sh\necho; cat >/dev/null; echo no go; exit 42\n"), 0700))
	t.Setenv("PATH", filepath.Join(f.root, "bin")+":"+os.Getenv("PATH"))
	change := f.submit("go", f.git(f.workspace, "rev-parse", "HEAD"))
	f.must(m.Run(f.s))
	change, err = f.s.Merge(change.ID)
	f.must(err)
	if a := change.Answer; a == nil || a.Outcome != work.Merged {
		t.Fatalf("%+v", a)
	}
}
