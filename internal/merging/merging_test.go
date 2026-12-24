package merging_test

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
	m, err := f.s.Submit(work.Merge{Attempt: a.Attempt, Who: ticket, Revision: revision, Report: work.Report{Changes: work.Lines(ticket)}})
	f.must(err)
	return m
}

// merge runs gui2 merge as a process of its own, and says whether it was killed
// where the stand-in for git was told to.
func (f fixture) merge(killed string) bool {
	f.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMergeProcess$", "-test.timeout=1m")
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
	if merging.Apart(t) {
		return
	}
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
		// Nor can a stage be accepted or reviewed at that version.
		if _, err = (merging.Merger{Authority: f.authority}).MainlineAt(m.Revision); err == nil || !strings.Contains(err.Error(), "published mainline commit") {
			t.Fatal(file, err)
		}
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
	if merging.Apart(t) {
		return
	}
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
	if merging.Apart(t) {
		return
	}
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
	if merging.Apart(t) {
		return
	}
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
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	t.Setenv("WORKERS", "any")
	p, err := project.Open(f.workspace)
	f.must(err)
	dir, err := p.Operations()
	f.must(err)
	pool := filepath.Join(f.root, ".local", "share", "gui2", "workers")
	f.must(os.MkdirAll(pool, 0700))
	f.must(os.WriteFile(filepath.Join(pool, "worker-0.log"), []byte("worker: machine /job /kept\n"), 0600))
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
	if merging.Apart(t) {
		return
	}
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
	f.must(os.WriteFile(filepath.Join(m.Pool, "worker-0.log"), []byte("worker: machine /job /kept\n"), 0600))
	f.must(os.WriteFile(filepath.Join(f.root, "bin", "ssh"), []byte("#!/bin/sh\necho; cat >/dev/null; echo no go; exit 42\n"), 0700))
	t.Setenv("PATH", filepath.Join(f.root, "bin")+":"+os.Getenv("PATH"))
	change := f.submit("go", f.git(f.workspace, "rev-parse", "HEAD"))
	f.must(m.Run(f.s))
	change, err = f.s.Merge(change.ID)
	f.must(err)
	if a := change.Answer; a == nil || a.Outcome != work.Merged {
		t.Fatalf("%+v", a)
	}
	if ok, err := m.RunCommand(f.workspace, "true", io.Discard); !ok || err != nil {
		t.Error("dev run asked a worker:", err)
	}
}

// Protects: many dev runs do not slow down this Mac and with it every merge. One
// without a lock waits, says so once, and runs when a lock is free, for as long
// as if it had not waited. A merge never waits for them.
func TestDevRunsLeaveTheMacToMerges(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	p, err := project.Open(f.workspace)
	f.must(err)
	m, err := merging.New(p, f.authority, "", "", os.Getenv("PATH"), nil)
	f.must(err)
	f.must(os.MkdirAll(m.Pool, 0700))
	var locks []*os.File
	for n := range max(1, runtime.NumCPU()/4) {
		lock, err := project.Lock(filepath.Join(m.Pool, fmt.Sprintf("mac-%d.lock", n+1)))
		if f.must(err); lock == nil {
			t.Fatal("a lock is taken")
		}
		locks = append(locks, lock)
	}
	// The limit is three seconds, less than the run waits.
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"budget": 1, "fast": {"any": {"run": "true"}}}`), 0600))
	stderr, err := os.Create(filepath.Join(f.root, "stderr"))
	f.must(err)
	os.Stderr = stderr // of this process only
	said := func() string {
		text, err := os.ReadFile(stderr.Name())
		f.must(err)
		return string(text)
	}
	var out strings.Builder
	ended := make(chan error, 1)
	go func() {
		ok, err := m.RunCommand(f.workspace, "echo ran", &out)
		if err == nil && !ok {
			err = errors.New("the command failed")
		}
		ended <- err
	}()
	began := time.Now()
	for said() == "" && time.Since(began) < 20*time.Second {
		time.Sleep(20 * time.Millisecond)
	}
	f.git(f.workspace, "checkout", "-q", "pipeline.json")
	change := f.submit("a", f.commit("c"))
	f.merge("")
	change, err = f.s.Merge(change.ID)
	f.must(err)
	if a := change.Answer; a == nil || a.Outcome != work.Merged {
		t.Errorf("the merge did not pass: %+v", a)
	}
	time.Sleep(time.Until(began.Add(4 * time.Second)))
	select {
	case err = <-ended:
		t.Fatal("the run did not wait:", err)
	default:
	}
	f.must(locks[len(locks)-1].Close())
	select {
	case err = <-ended:
		f.must(err)
	case <-time.After(20 * time.Second):
		t.Fatal("the run did not get the free lock")
	}
	if out.String() != "ran\n\nRan on this Mac.\n" || said() != "No place is free for this command. It waits.\n" {
		t.Errorf("%q, and on stderr %q", &out, said())
	}
}

// All projects of a user have the same workers, or a few projects fill the pool.
// The list of the first that names any stays in force, and nobody edits anything.
func TestWorkersAreShared(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(f.root, "other")
	f.git(f.root, "init", "-q", other)
	one, err := project.Open(f.workspace)
	f.must(err)
	two, err := project.Establish(project.Session{Home: f.root, ID: "another"}, "other", other)
	f.must(err)
	for i, c := range []struct {
		p         project.Project
		own, want []string
	}{
		{two, nil, nil},
		{one, []string{"srv1", "laptop"}, []string{"srv1", "laptop"}},
		{two, nil, []string{"srv1", "laptop"}},
		{two, []string{"desktop"}, []string{"srv1", "laptop"}},
	} {
		m, err := merging.New(c.p, f.authority, "", "", "", c.own)
		f.must(err)
		if !slices.Equal(m.Workers, c.want) || m.Pool != filepath.Join(f.root, ".local", "share", "gui2", "workers") {
			t.Errorf("%d: %v in %s", i, m.Workers, m.Pool)
		}
	}
}

// The project's folder follows main, and nobody loses work by it: where Git
// cannot move it without touching what is there, it stays exactly as it is, the
// change is merged all the same, and a later merge takes the folder along. Main
// is read with every file, also one that git archive would leave out.
func TestFolderFollowsMain(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	beside := filepath.Join(f.root, "beside")
	f.git(f.workspace, "worktree", "add", "-q", "--detach", beside, "start")
	write := func(dir, name, text string) { f.must(os.WriteFile(filepath.Join(dir, name), []byte(text), 0600)) }
	// merged has a change with one file merged, and gives main as it is then.
	merged := func(ticket, name string) string {
		t.Helper()
		f.git(beside, "fetch", "-q", f.authority, "main")
		f.git(beside, "checkout", "-q", "--detach", "FETCH_HEAD")
		write(beside, name, ticket)
		f.git(beside, "add", "-f", name)
		f.git(beside, "commit", "-qm", ticket)
		m := f.submit(ticket, f.git(beside, "rev-parse", "HEAD"))
		f.merge("")
		m, err := f.s.Merge(m.ID)
		f.must(err)
		main := f.git(f.authority, "rev-parse", "main")
		if m.Answer == nil || m.Answer.Outcome != work.Merged || m.Answer.Main != main {
			t.Fatalf("%s: %+v", ticket, m.Answer)
		}
		return main
	}
	state := func() string {
		out := f.git(f.workspace, "rev-parse", "--symbolic-full-name", "HEAD") + "\n" + f.git(f.workspace, "rev-parse", "HEAD") + "\n" +
			f.git(f.workspace, "status", "--porcelain", "--ignored") + "\n" + f.git(f.workspace, "diff", "HEAD") + "\n" + f.git(f.workspace, "stash", "list")
		for _, name := range []string{"shared", "new", "private"} {
			text, _ := os.ReadFile(filepath.Join(f.workspace, name))
			out += "\n" + name + ": " + string(text)
		}
		return out
	}
	follows := func(ticket, name string) {
		t.Helper()
		if main, head := merged(ticket, name), f.git(f.workspace, "rev-parse", "main"); head != main {
			t.Fatalf("%s: the folder is at %s, main at %s", ticket, head, main)
		}
	}
	stays := func(ticket, name string) {
		t.Helper()
		before := state()
		merged(ticket, name)
		if after := state(); after != before {
			t.Fatalf("%s: before\n%s\nafter\n%s", ticket, before, after)
		}
	}
	f.git(f.workspace, "config", "merge.autostash", "true")
	f.git(f.workspace, "config", "user.name", "fixture")
	f.git(f.workspace, "config", "user.email", "fixture@example.invalid")

	write(beside, ".gitattributes", "shared export-ignore\n")
	f.git(beside, "add", ".gitattributes")
	follows("clean", "shared")
	var files []string
	f.must(merging.Merger{Authority: f.authority}.Files(func(name string, _ []byte) { files = append(files, name) }))
	if !slices.Contains(files, "shared") {
		t.Fatal("main is read without a file that is marked export-ignore:", files)
	}

	write(f.workspace, "pipeline.json", "mine")
	write(f.workspace, "staged", "mine")
	f.git(f.workspace, "add", "staged")
	follows("changed elsewhere", "shared")
	if s := f.git(f.workspace, "status", "--porcelain", "-uno"); s != "M pipeline.json\nA  staged" {
		t.Fatalf("the changes are now %q", s)
	}
	f.git(f.workspace, "reset", "-q", "--hard")

	write(f.workspace, "shared", "mine")
	stays("changed here", "shared")
	f.git(f.workspace, "reset", "-q", "--hard")

	write(f.workspace, "new", "mine")
	stays("untracked", "new")
	f.must(os.Remove(filepath.Join(f.workspace, "new")))
	write(f.workspace, ".git/info/exclude", "private\n")
	write(f.workspace, "private", "mine")
	stays("ignored", "private")
	f.must(os.Remove(filepath.Join(f.workspace, "private")))
	follows("nothing in the way", "shared")

	f.git(f.workspace, "checkout", "-q", "-b", "elsewhere")
	stays("another branch", "shared") // Its files; the branch main moves.
	if main := f.git(f.workspace, "rev-parse", "main"); main != f.git(f.authority, "rev-parse", "main") {
		t.Fatal("beside another branch, main stays at", main)
	}
	f.git(f.workspace, "checkout", "-q", "main")
	f.git(f.workspace, "commit", "-q", "--allow-empty", "-m", "own")
	stays("own commit", "shared")

	// It goes away while the change is being checked.
	gone := f.workspace + "-gone"
	write(beside, "pipeline.json", fmt.Sprintf(`{"fast": {"gone": {"run": "mv '%s' '%s'"}}}`, f.workspace, gone))
	f.git(beside, "add", "pipeline.json")
	merged("gone", "shared")
	if _, err := os.Stat(gone); err != nil {
		t.Fatal(err)
	}
}

// Protects: the real size of a change is that of the merge, with lines that go.
// Of a moved file only what is different counts.
func TestChangedLines(t *testing.T) {
	f := newFixture(t)
	write := func(name, text string) {
		f.must(os.WriteFile(filepath.Join(f.workspace, name), []byte(text), 0600))
	}
	write("old", "1\n2\n3\n")
	write("here", "1\n2\n3\n4\n5\n6\n")
	f.git(f.workspace, "add", ".")
	f.git(f.workspace, "commit", "-qm", "before")
	f.git(f.workspace, "checkout", "-qb", "side")
	f.git(f.workspace, "mv", "here", "moved")
	write("moved", "1\n2\n3\n4\n5\n6\n7\n")
	write("old", "1\n4\n")
	write("new ü", "1\n2\n")
	write("binary", "\x00")
	f.git(f.workspace, "add", ".")
	f.git(f.workspace, "commit", "-qm", "change")
	f.git(f.workspace, "checkout", "-q", "-")
	f.git(f.workspace, "merge", "-q", "--no-ff", "-m", "merge", "side")
	got := map[string]int{}
	f.must((merging.Merger{Authority: f.workspace}).Changed("HEAD", func(name string, lines int) { got[name] = lines }))
	if want := map[string]int{"old": 3, "moved": 1, "new ü": 2, "binary": 0}; !maps.Equal(got, want) {
		t.Error(got)
	}
}
