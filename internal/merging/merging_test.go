package merging_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/development"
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
	return f.submitFrom(f.root, ticket, revision)
}

func (f fixture) submitFrom(root, ticket, revision string) *work.Merge {
	f.Helper()
	a, err := f.s.Take(ticket, f.order(ticket))
	f.must(err)
	f.must(f.s.Attach(work.Target{Attempt: a.Attempt, Session: project.Session{Home: f.root, ID: "worker-" + ticket}, Root: root, Base: "base"}))
	m, err := f.s.Submit(work.Merge{Attempt: a.Attempt, Who: ticket, Revision: revision, Report: work.Report{Changes: work.Lines(ticket)}})
	f.must(err)
	return m
}

// merge runs gui2 merge as a process of its own, and says whether it was killed
// where the stand-in for git was told to.
func (f fixture) merge(killed string) bool {
	f.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMergeProcess$", "-test.timeout=5m")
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
all=$*
case "$KILL:${all#-c core.hooksPath=/dev/null }" in
noted:"ls-tree --name-only"*|checked:update-ref*) kill -9 $PPID; sleep 9;;
moved:update-ref*) %[1]s "$@"; kill -9 $PPID; sleep 9;;
joined:*"commit-tree "*"Checked only"*) kill -9 $PPID; sleep 9;;
recorded:update-ref*) touch %[2]s/second;;
recorded:rev-list*--invert-grep*) test ! -e %[2]s/second || mv %[2]s/second %[2]s/third 2>/dev/null; if test -e %[2]s/third && ! mkdir %[2]s/last 2>/dev/null; then kill -9 $PPID; sleep 9; fi;;
esac
exec %[1]s "$@"
`, real, root)), 0700))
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

// outside puts a commit without a ticket in line.
func (f fixture) outside(revision string) *work.Merge {
	f.Helper()
	m, err := f.s.Submit(work.Merge{Who: work.Outside, Revision: revision})
	f.must(err)
	return m
}

// answer is what the change has been told by now.
func (f fixture) answer(m *work.Merge) work.MergeAnswer {
	f.Helper()
	m, err := f.s.Merge(m.ID)
	f.must(err)
	if m.Answer == nil {
		f.Fatal(m.Ticket, m.Revision, "has no answer")
	}
	return *m.Answer
}

// A merge that is killed neither loses a change nor puts it in twice, and
// meanwhile nobody can take the ticket away. All changes that were checked
// together are recorded with the version that was checked, and no other counts.
// One that is only found on main has no beginning of a try.
func TestKilledMergeIsFinishedByTheNext(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	manager := project.Session{Home: f.root, ID: "manager"}
	merger := merging.Merger{Dir: filepath.Join(f.root, "merging"), Authority: f.authority}
	for _, moment := range []string{"joined", "noted", "checked", "moved", "recorded"} {
		before := f.git(f.authority, "rev-parse", "main")
		group := []*work.Merge{f.submit(moment, f.commit(moment)), f.outside(f.commit(moment + "-outside")), f.submit(moment+"-last", f.commit(moment+"-last"))}
		if !f.merge(moment) {
			t.Fatal("not killed when it had", moment)
		}
		if now := f.git(f.authority, "rev-parse", "main"); (now != before) != (moment == "moved" || moment == "recorded") {
			t.Fatal(moment, "main was", before, "and is", now)
		}
		if err := f.s.End(manager, work.Ended{Ticket: moment + "-last", Reason: "too late"}, false); err == nil && moment != "joined" {
			t.Fatal("withdrawn during its merge")
		} else if err == nil {
			group = group[:2]
		}
		f.merge("")
		parents := f.git(f.authority, "log", "--first-parent", "--format=%P", "main")
		tip := f.git(f.authority, "rev-parse", "main")
		for i, m := range group {
			a := f.answer(m)
			if a.Outcome != work.Merged || a.Main != tip || strings.Count(parents, m.Revision) != 1 {
				t.Fatalf("%s: main %s, %+v, parents %s", moment, tip, a, parents)
			}
			if i < len(group)-1 && a.Seconds != nil {
				t.Fatalf("%s: the seconds of the check count more than once: %+v", moment, a)
			}
			if found := moment == "moved" || moment == "recorded" && i > 0; a.Began.IsZero() != found {
				t.Fatalf("%s: change %d has the beginning %v", moment, i, a.Began)
			}
			if m.Ticket == "" {
				continue
			}
			r, err := f.s.Receipt(m.Attempt)
			f.must(err)
			if r == nil || r.Report != m.Report {
				t.Fatalf("%s: the report is lost: %+v", moment, r)
			}
			// What its reviewer is told of a version without a check.
			if c := merger.MergeCheck(f.s, m.Revision); c.Outcome != "missing" || c.Run != "" {
				t.Fatalf("%s: %+v", moment, c)
			}
		}
		if c := merger.MergeCheck(f.s, tip); c.Outcome != "pass" || filepath.Base(c.Run) != fmt.Sprint(group[len(group)-1].ID) {
			t.Fatalf("%s: %+v", moment, c)
		}
		if _, err := merger.MainlineAt(tip); err != nil {
			t.Fatal(moment, err)
		}
		if _, err := merger.MainlineAt(f.git(f.authority, "rev-parse", "main^1")); err == nil {
			t.Fatal(moment, "a version that was not checked can be accepted")
		}
		if open, err := f.s.Unfinished(); err != nil || len(open) != 0 {
			t.Fatal("the ticket is not complete", open, err)
		}
	}
}

// Changes that wait together are checked once, and one that fails or is in
// conflict costs only itself its merge. A pause during the check stops the
// tickets, and a commit without one goes on. Each has the beginning of its last
// try, so that the tries before it count as waiting.
func TestWaitingChangesAreMergedTogether(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	ran, stop := filepath.Join(f.root, "ran"), filepath.Join(f.root, "stop")
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(fmt.Sprintf(`{"fast": {"all": {"run": "echo >>'%[1]s'; test -e '%[1]s-first' || touch '%[1]s-first'; while test -e '%[2]s'; do sleep 0.1; done; test ! -e bad"}}}`, ran, stop)), 0600))
	f.git(f.workspace, "commit", "-qam", "count")
	f.git(f.workspace, "tag", "-f", "start")
	f.git(f.workspace, "push", "-q", f.authority, "start^{commit}:refs/heads/main")
	runs := func() int {
		text, _ := os.ReadFile(ran)
		f.must(os.RemoveAll(ran))
		return len(text)
	}

	good := []*work.Merge{f.submit("one", f.commit("one")), f.submit("two", f.commit("two"))}
	f.git(f.workspace, "checkout", "-q", "--detach", "start")
	f.must(os.WriteFile(filepath.Join(f.workspace, "one"), []byte("another"), 0600))
	f.git(f.workspace, "add", "one")
	f.git(f.workspace, "commit", "-qm", "conflict")
	conflict := f.submit("conflict", f.git(f.workspace, "rev-parse", "HEAD"))
	good = append(good, f.outside(f.commit("outside")), f.submit("four", f.commit("four")))
	bad := f.submit("bad", f.commit("bad"))
	good = append(good, f.submit("five", f.commit("five")), f.submit("six", f.commit("six")))
	f.merge("")
	for _, m := range good {
		if a := f.answer(m); a.Outcome != work.Merged {
			t.Errorf("%s: %+v", m.Ticket, a)
		}
	}
	if a := f.answer(conflict); a.Outcome != work.NotMerged || !slices.Equal(a.Conflicts, []string{"one"}) {
		t.Errorf("%+v", a)
	}
	if a := f.answer(bad); a.Outcome != work.NotMerged || len(a.Failed) != 1 {
		t.Errorf("%+v", a)
	}
	t.Log("the check ran", runs(), "times")
	first, err := os.Stat(ran + "-first")
	f.must(err)
	// The first try has all but the conflict. After it one, two and outside pass
	// together, then four fails with bad and passes alone, bad fails alone, the
	// conflict is found, and five and six pass.
	last := first.ModTime()
	for i, group := range [][]*work.Merge{{good[0], good[1], good[2]}, {good[3]}, {bad}, {conflict}, {good[4], good[5]}} {
		began := f.answer(group[0]).Began
		if !began.After(last) {
			t.Errorf("try %d began at %v, not after %v", i, began, last)
		}
		for _, m := range group {
			if a := f.answer(m); !a.Began.Equal(began) {
				t.Errorf("%s has another beginning than its group: %v, not %v", m.Ticket, a.Began, began)
			}
		}
		last = began
	}

	three := []*work.Merge{f.submit("seven", f.commit("seven")), f.submit("eight", f.commit("eight")), f.submit("nine", f.commit("nine"))}
	f.merge("")
	if n := runs(); n != 1 || f.answer(three[0]).Main != f.answer(three[2]).Main {
		t.Error("three changes were checked", n, "times")
	}
	// Each can be taken back alone, and has its own size.
	var files []string
	f.must(merging.Merger{Authority: f.authority}.Changed(f.answer(three[1]).Main, three[1].Revision, func(name string, _ int) { files = append(files, name) }))
	if !slices.Equal(files, []string{"eight"}) {
		t.Error(files)
	}

	f.must(os.WriteFile(stop, nil, 0600))
	paused, free := f.submit("paused", f.commit("paused")), f.outside(f.commit("free"))
	done := make(chan bool)
	go func() { defer close(done); f.merge("") }()
	for {
		if _, err := os.Stat(ran); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.must(f.s.Pause(project.Session{Home: f.root, ID: "manager"}, true))
	f.must(os.Remove(stop))
	<-done
	held := f.answer(paused)
	if held.Outcome != work.StillWaits || held.Reason != "The project is paused." || held.Began.IsZero() {
		t.Errorf("%+v", held)
	}
	if a := f.answer(free); a.Outcome != work.Merged || a.Main != f.git(f.authority, "rev-parse", "main") {
		t.Errorf("%+v", a)
	}
	if out := f.git(f.authority, "ls-tree", "--name-only", "main", "paused"); out != "" {
		t.Error("merged during the pause")
	}
	f.must(f.s.Pause(project.Session{Home: f.root, ID: "manager"}, false))
	f.must(f.s.RetryMerges())
	f.merge("")
	if a := f.answer(paused); a.Outcome != work.Merged || !a.Began.After(held.Began) {
		t.Errorf("%+v", a)
	}
}

// Protects: a faulty change among many holds up the others only for the rounds
// that find it, and what is remembered for that refuses nobody else, leaves
// nobody in line and merges nobody twice, whatever happens meanwhile.
func TestFaultIsSoughtOnlyWhereItCanBe(t *testing.T) {
	for _, c := range []struct {
		name, line string
		fails      []int // rounds that fail for nothing
		during     int   // the round in which this happens:
		happens    func(f fixture, rows map[string]*work.Merge)
		rounds     string
	}{
		{name: "one in each half", line: "axcy", rounds: "acxy ax a ax a acy ac acy ac"},
		{name: "two that fail only together", line: "avcw", rounds: "acvw av acv acvw acv"},
		{name: "the group and its half for nothing", line: "abcd", fails: []int{1, 2}, rounds: "abcd ab a ab abcd"},
		{name: "a new change, and one is to be taken back", line: "abcdexgh", during: 2, happens: func(f fixture, rows map[string]*work.Merge) {
			rows["i"] = f.outside(f.commit("i"))
			if err := f.s.End(project.Session{Home: f.root, ID: "manager"}, work.Ended{Ticket: "h", Reason: "too late"}, false); err == nil {
				f.Error("withdrawn during its merge")
			}
		}, rounds: "abcdeghx abcd abcdex abcde abcdex abcde abcdeghi"},
		{name: "somebody else brings two of them to main", line: "abcdefgh", fails: []int{1}, during: 3, happens: func(f fixture, rows map[string]*work.Merge) {
			for _, letter := range []string{"f", "h"} { // one that is being tried, and one of the rest
				revision := rows[letter].Revision
				tree := f.git(f.authority, "merge-tree", "--write-tree", "main", revision)
				f.git(f.authority, "update-ref", "refs/heads/main", f.git(f.authority, "commit-tree", tree, "-p", "main", "-p", revision, "-m", "by hand"))
			}
		}, rounds: "abcdefgh abcd abcdef abcdefh abcdefgh"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if merging.Apart(t) {
				return
			}
			f := newFixture(t)
			at := func(name string) string { return filepath.Join(f.root, name) }
			write := func(name, text string) { f.must(os.WriteFile(at(name), []byte(text), 0600)) }
			// A round writes down the changes that it has, with those on main.
			// x and y are faulty, and v and w are if they are together. After one that
			// fails alone comes main's own check.
			run := fmt.Sprintf(`cd '%s'; n=$(ls "$OLDPWD" | grep -x . | tr -d '\n'); echo $n >>ran; r=$(wc -l <ran | tr -d ' '); while test -e hold-$r; do sleep 0.05; done; test ! -e fails-$r && case $n in *[xy]*|*v*w*) false;; esac`, f.root)
			text, err := json.Marshal(map[string]any{"fast": map[string]any{"all": map[string]any{"run": run}}})
			f.must(err)
			write("project/pipeline.json", string(text))
			f.git(f.workspace, "commit", "-qam", "rounds")
			f.git(f.workspace, "tag", "-f", "start")
			f.git(f.workspace, "push", "-q", f.authority, "start^{commit}:refs/heads/main")
			rows := map[string]*work.Merge{}
			for _, letter := range strings.Split(c.line, "") {
				if revision := f.commit(letter); letter == "h" {
					rows[letter] = f.submit(letter, revision)
				} else {
					rows[letter] = f.outside(revision)
				}
			}
			for _, n := range c.fails {
				write(fmt.Sprint("fails-", n), "")
			}
			rounds := func() []string {
				text, _ := os.ReadFile(at("ran"))
				return strings.Fields(string(text))
			}
			hold := fmt.Sprint("hold-", c.during)
			if c.happens != nil {
				write(hold, "")
			}
			done := make(chan bool)
			go func() { defer close(done); f.merge("") }()
			if c.happens != nil {
				for began := time.Now(); len(rounds()) < c.during && time.Since(began) < 40*time.Second; {
					time.Sleep(10 * time.Millisecond)
				}
				c.happens(f, rows)
				f.must(os.Remove(at(hold)))
			}
			<-done
			if got := strings.Join(rounds(), " "); got != c.rounds {
				t.Errorf("%s: the rounds were\n%s, not\n%s", c.name, got, c.rounds)
			}
			parents := f.git(f.authority, "log", "--first-parent", "--format=%P", "main")
			for letter, m := range rows {
				want, times := work.Merged, 1
				if strings.Contains("xyw", letter) {
					want, times = work.NotMerged, 0
				}
				if a := f.answer(m); a.Outcome != want || strings.Count(parents, m.Revision) != times {
					t.Errorf("%s: %s is on main %d times, %+v", c.name, letter, strings.Count(parents, m.Revision), a)
				}
			}
		})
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

// Protects: the disk of this Mac. Old compiled code goes after a merge also if a
// worker made its checks, new code stays, and if that fails, the merge does not.
// Only a large test log goes sooner; other new files of its size can be in use.
func TestMergeClearsTheCache(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	bin := filepath.Join(f.root, "bin")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	p, err := project.Open(f.workspace)
	f.must(err)
	archive := filepath.Join(f.root, "modules.tar.gz")
	m, err := merging.New(p, f.authority, archive, archive, os.Getenv("PATH"), []string{"any"})
	f.must(err)
	f.must(os.WriteFile(filepath.Join(m.Pool, "worker-0.log"), []byte("worker: machine /job /kept\n"), 0600))
	f.must(os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho; cat >/dev/null; exit 41\n"), 0700))
	cache := filepath.Join(m.Dir, "gocache", "00")
	f.must(os.MkdirAll(cache, 0700))
	for name, minutes := range map[string]time.Duration{"old-a": 110, "old-d": 110, "new-a": 90, "new-d": 90} {
		f.must(os.WriteFile(filepath.Join(cache, name), nil, 0600))
		then := time.Now().Add(-minutes * time.Minute)
		f.must(os.Chtimes(filepath.Join(cache, name), then, then))
	}
	large := func(path, start string, minutes time.Duration) {
		t.Helper()
		f.must(os.WriteFile(path, append([]byte(start), make([]byte, 6<<20)...), 0600))
		then := time.Now().Add(-minutes * time.Minute)
		f.must(os.Chtimes(path, then, then))
	}
	large(filepath.Join(cache, "log-20-d"), "# test log\n", 20)
	large(filepath.Join(cache, "log-5-d"), "# test log\n", 5)
	large(filepath.Join(cache, "code-20-d"), "!<arch>\n", 20)
	merge := func(name string) (log string) {
		t.Helper()
		change := f.submit(name, f.commit(name))
		file, err := os.Create(filepath.Join(f.root, "log"))
		f.must(err)
		defer file.Close()
		real := os.Stderr
		os.Stderr = file
		err = m.Run(f.s)
		os.Stderr = real
		f.must(err)
		change, err = f.s.Merge(change.ID)
		f.must(err)
		if a := change.Answer; a == nil || a.Outcome != work.Merged {
			t.Fatalf("%s: %+v", name, a)
		}
		text, err := os.ReadFile(file.Name())
		f.must(err)
		return string(text)
	}
	log := merge("c")
	left, err := filepath.Glob(filepath.Join(cache, "*"))
	f.must(err)
	var names []string
	for _, path := range left {
		names = append(names, filepath.Base(path))
	}
	if strings.Join(names, " ") != "code-20-d log-5-d new-a new-d" || log != "" {
		t.Fatal("left in the cache:", names, log)
	}
	// The cache of the sandbox is cleared too. A file there cannot be deleted.
	shut := filepath.Join(m.Dir, "closed-checks", "gocache")
	f.must(os.MkdirAll(shut, 0700))
	f.must(os.MkdirAll(filepath.Join(shut, "..", "gotmp"), 0700))
	f.must(os.Rename(filepath.Join(cache, "new-a"), filepath.Join(shut, "old-a")))
	then := time.Now().Add(-110 * time.Minute)
	f.must(os.Chtimes(filepath.Join(shut, "old-a"), then, then))
	large(filepath.Join(shut, "log-d"), "# test log\n", 20)
	f.must(os.Chmod(shut, 0500))
	log = merge("b")
	f.must(os.Chmod(shut, 0700))
	if !strings.Contains(log, "old-a") || !strings.Contains(log, "log-d") || !strings.Contains(log, "Permission denied") || strings.Contains(log, "case $1") {
		t.Error("the log has not just the failure:", log)
	}
	if log = merge("a"); log != "" {
		t.Error("the log has a failure that is over:", log)
	}
	if left, err = filepath.Glob(filepath.Join(shut, "*")); err != nil || len(left) != 0 {
		t.Error("left in the cache of the sandbox:", left, err)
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

// Protects: a dev run finds the inputs of every check, also one that two of them
// name. One that is missing is named before anything runs.
func TestDevRunHasTheInputsOfAllChecks(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	p, err := project.Open(f.workspace)
	f.must(err)
	inputs := filepath.Join(f.root, "inputs")
	f.must(os.Mkdir(inputs, 0700))
	m, err := merging.New(p, f.authority, "", "", os.Getenv("PATH"), nil)
	f.must(err)
	m.Inputs = inputs
	for _, name := range []string{"inputs/one", "inputs/two"} {
		f.must(os.WriteFile(filepath.Join(f.root, name), []byte(name+"\n"), 0600))
	}
	run := func(second, command string) (string, bool, error) {
		f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"fast": {"a": {"run": "true", "inputs": ["one"]}, "b": {"run": "true", "inputs": ["one", "`+second+`"]}}}`), 0600))
		var out strings.Builder
		ok, err := m.RunCommand(f.workspace, command, &out)
		return out.String(), ok, err
	}
	if out, ok, err := run("two", `cd "$GUI2_INPUTS" && cat *`); err != nil || !ok || out != "inputs/one\ninputs/two\n\nRan on this Mac.\n" {
		t.Errorf("%q %v %v", out, ok, err)
	}
	ran := filepath.Join(f.root, "ran")
	if out, ok, err := run("three", "touch '"+ran+"'"); err == nil || ok || !strings.Contains(err.Error(), "inputs/three") {
		t.Errorf("a missing input: %q %v %v", out, ok, err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command ran without an input")
	}
}

// Protects: a dev run has the files that the check of a merge would have, also
// those that Git tracks although .gitignore names them, as they lie in the
// checkout, and leaves the checkout as it was. Otherwise it judges other files.
func TestDevRunTakesTrackedFiles(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	p, err := project.Open(f.workspace)
	f.must(err)
	m, err := merging.New(p, f.authority, "", "", os.Getenv("PATH"), nil)
	f.must(err)
	write := func(root, name, text string) {
		t.Helper()
		f.must(os.WriteFile(filepath.Join(root, name), []byte(text+"\n"), 0600))
	}
	write(f.workspace, ".gitignore", "*.i")
	for _, name := range []string{"same.i", "changed.i", "committed.i", "deleted.i"} {
		write(f.workspace, name, "old")
	}
	f.git(f.workspace, "add", "-f", ".")
	f.git(f.workspace, "commit", "-qm", "tracked and ignored")
	worktree := filepath.Join(f.root, "worktree") // as for a ticket or a review
	f.git(f.workspace, "worktree", "add", "-q", "--detach", worktree)
	for _, root := range []string{f.workspace, worktree} {
		write(root, "committed.i", "in no commit of main's repository")
		f.git(root, "commit", "-qam", "change")
		write(root, "changed.i", "changed")
		f.must(os.Remove(filepath.Join(root, "deleted.i")))
		write(root, "forced.i", "forced")
		f.git(root, "add", "-f", "forced.i")
		write(root, "untracked.i", "untracked")
		write(root, "new", "new")
		index := f.git(root, "rev-parse", "--path-format=absolute", "--git-path", "index")
		before, err := os.ReadFile(index)
		f.must(err)
		files := f.git(root, "--no-optional-locks", "status", "--porcelain", "--ignored")
		var out strings.Builder
		ok, err := m.RunCommand(root, "grep . *.i new", &out)
		want := "changed.i:changed\ncommitted.i:in no commit of main's repository\nforced.i:forced\nsame.i:old\nnew:new\n\nRan on this Mac.\n"
		if err != nil || !ok || out.String() != want {
			t.Errorf("%s: %v %v %s", root, ok, err, &out)
		}
		after, err := os.ReadFile(index)
		f.must(err)
		if string(after) != string(before) || f.git(root, "--no-optional-locks", "status", "--porcelain", "--ignored") != files {
			t.Error("the run changed the checkout", root)
		}
	}
}

// Protects: a mistake in pipeline.json is named with the words of dev submit before
// the command of a dev run starts, also a name that would open a file beside the
// folder for inputs. Where no check is named, the command runs.
func TestDevRunNamesTheMistake(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	p, err := project.Open(f.workspace)
	f.must(err)
	m, err := merging.New(p, f.authority, "", "", os.Getenv("PATH"), nil)
	f.must(err)
	file, ran := filepath.Join(f.workspace, "pipeline.json"), filepath.Join(f.root, "ran")
	for i, text := range []string{"no JSON", `{"fast": {"a": {"run": "true", "inputs": ["../secret"]}}}`} {
		f.must(os.WriteFile(file, []byte(text), 0600))
		ok, err := m.RunCommand(f.workspace, "touch '"+ran+"'", io.Discard)
		if _, missing := os.Stat(ran); missing == nil {
			t.Fatal("the command ran with", text)
		}
		f.git(f.workspace, "commit", "-qam", "mistake")
		change := f.submit(fmt.Sprintf("mistake-%d", i), f.git(f.workspace, "rev-parse", "HEAD"))
		f.merge("")
		reason := f.answer(change).Reason
		want := "dev run did not start the command: " + reason + ". Correct the file first; without it the command would not get the inputs of the checks."
		if ok || err == nil || err.Error() != want || strings.Count(want, "pipeline.json:") != 1 {
			t.Errorf("%s: %v %v, and dev submit says %q", text, ok, err, reason)
		}
	}
	runs := func(what string) {
		t.Helper()
		if ok, err := m.RunCommand(f.workspace, "true", io.Discard); err != nil || !ok {
			t.Errorf("%s: %v %v", what, ok, err)
		}
	}
	f.must(os.WriteFile(file, []byte(`{"fast": {}}`), 0600))
	runs("an empty fast")
	f.must(os.Remove(file))
	runs("no pipeline.json")
}

// Protects: a dev run that is killed, as the shell tool does after its timeout,
// leaves nothing running on this Mac beside the runs that get its lock.
func TestKilledDevRunEndsItsCommand(t *testing.T) {
	if workspace := os.Getenv("KILLED_RUN"); workspace != "" {
		p, err := project.Open(workspace)
		if err != nil {
			t.Fatal(err)
		}
		m, err := merging.New(p, filepath.Join(filepath.Dir(workspace), "authority.git"), "", "", os.Getenv("PATH"), nil)
		if err == nil {
			_, err = m.RunCommand(workspace, os.Getenv("COMMAND"), io.Discard)
		}
		t.Fatal("the run ended by itself:", err)
	}
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	for n := range 5 {
		pids := filepath.Join(f.root, fmt.Sprintf("pids-%d", n))
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "KILLED_RUN="+f.workspace, "TMPDIR="+f.root,
			fmt.Sprintf("COMMAND=sleep 60 & echo $$ $! >%[1]s.new; mv %[1]s.new %[1]s; wait", pids))
		f.must(cmd.Start())
		var text []byte
		for began := time.Now(); len(text) == 0 && time.Since(began) < 20*time.Second; time.Sleep(20 * time.Millisecond) {
			text, _ = os.ReadFile(pids)
		}
		f.must(cmd.Process.Kill())
		_ = cmd.Wait()
		if len(text) == 0 {
			t.Fatal("the command did not begin in run", n)
		}
		for _, word := range strings.Fields(string(text)) {
			pid, err := strconv.Atoi(word)
			f.must(err)
			began := time.Now()
			for syscall.Kill(pid, 0) == nil {
				if time.Since(began) > 5*time.Second {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Errorf("run %d left process %d", n, pid)
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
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

// Protects: a hook that a change brings does not run outside its border because
// GUI 2 uses Git, in a project that keeps its hooks among its files.
func TestNoHookOfAChangeRuns(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	ran := filepath.Join(f.root, "ran")
	f.git(f.workspace, "checkout", "-q", "--detach", "start")
	f.must(os.Mkdir(filepath.Join(f.workspace, "hooks"), 0700))
	for _, name := range []string{"post-merge", "post-checkout", "reference-transaction"} {
		f.must(os.WriteFile(filepath.Join(f.workspace, "hooks", name), []byte(fmt.Sprintf("#!/bin/sh\necho %s >> '%s'\n", name, ran)), 0700))
	}
	f.git(f.workspace, "add", "hooks")
	f.git(f.workspace, "commit", "-qm", "hooks")
	change := f.git(f.workspace, "rev-parse", "HEAD")
	f.git(f.workspace, "checkout", "-q", "main")
	f.git(f.workspace, "config", "core.hooksPath", "hooks")
	none := func(when string) {
		t.Helper()
		if names, err := os.ReadFile(ran); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: hooks ran: %q %v", when, names, err)
			f.must(os.RemoveAll(ran))
		}
	}

	f.submit("hooks", change)
	f.merge("")
	if _, err := os.Stat(filepath.Join(f.workspace, "hooks", "post-merge")); err != nil {
		t.Fatal("the folder did not follow:", err)
	}
	none("the folder follows")
	p, err := project.Open(f.workspace)
	f.must(err)
	main := f.git(f.authority, "rev-parse", "main")
	_, err = development.Checkout(p, filepath.Join(f.root, "ticket"), main)
	f.must(err)
	none("a worktree for an implementer")
	_, err = development.ReviewCheckout(p, filepath.Join(f.root, "review"), main)
	f.must(err)
	none("a worktree for a reviewer")

	f.git(f.workspace, "checkout", "-q", "--detach")
	if _, err = os.Stat(ran); err != nil {
		t.Fatal("a person's own Git runs no hooks any more:", err)
	}
}

// Protects: a refusal names the main it was tried with, and that can be merged
// in the worktree at once, also while the project's folder stays behind.
func TestRefusalNamesMain(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f := newFixture(t)
	commit := func(dir, name, text string) string {
		f.must(os.WriteFile(filepath.Join(dir, name), []byte(text), 0600))
		f.git(dir, "add", name)
		f.git(dir, "commit", "-qm", text)
		return f.git(dir, "rev-parse", "HEAD")
	}
	// The folder has never seen this main, and has a file in its way.
	other, beside := filepath.Join(f.root, "other"), filepath.Join(f.root, "beside")
	f.git(f.root, "clone", "-q", f.authority, other)
	main := commit(other, "shared", "theirs")
	f.git(other, "push", "-q", "origin", "HEAD:main")
	f.must(os.WriteFile(filepath.Join(f.workspace, "shared"), []byte("mine"), 0600))
	f.git(f.workspace, "worktree", "add", "-q", "--detach", beside, "start")
	try := func(ticket, revision string) work.MergeAnswer {
		t.Helper()
		m := f.submit(ticket, revision)
		f.merge("")
		m, err := f.s.Merge(m.ID)
		f.must(err)
		if m.Answer == nil {
			t.Fatal(ticket, "has no answer")
		}
		return *m.Answer
	}
	if a := try("failed", commit(beside, "bad", "bad")); a.Outcome != work.NotMerged || len(a.Failed) != 1 || a.Main != main {
		t.Fatalf("%+v, main is %s", a, main)
	}
	f.git(beside, "cat-file", "-e", main)
	f.git(beside, "checkout", "-q", "--detach", "start")
	main = commit(other, "more", "more") // which the folder has not seen either
	f.git(f.authority, "fetch", "-q", other, "HEAD:main")
	a := try("conflict", commit(beside, "shared", "ours"))
	if a.Outcome != work.NotMerged || !slices.Equal(a.Conflicts, []string{"shared"}) || a.Main != main {
		t.Fatalf("%+v, main is %s", a, main)
	}
	f.git(beside, "merge", "-q", "-X", "ours", "-m", "joined", a.Main)
	if a = try("joined", f.git(beside, "rev-parse", "HEAD")); a.Outcome != work.Merged {
		t.Fatalf("%+v", a)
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
	f.must((merging.Merger{Authority: f.workspace}).Changed("HEAD", f.git(f.workspace, "rev-parse", "side"), func(name string, lines int) { got[name] = lines }))
	if want := map[string]int{"old": 3, "moved": 1, "new ü": 2, "binary": 0}; !maps.Equal(got, want) {
		t.Error(got)
	}
}
