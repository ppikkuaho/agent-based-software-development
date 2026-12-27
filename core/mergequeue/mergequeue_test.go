package mergequeue_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"core/housekeeping"
	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/storage"
)

// fixture is a project whose main has one commit, and a queue that has started.
type fixture struct {
	*testing.T
	work  string // the folder in which the test makes commits
	store *storage.Store
	queue mergequeue.Door
	news  chan news
	pool  *pool
	// folder is the person's own, which follows main; "": there is none now.
	folder string
}

// news is one call of changed, and what Main said inside it.
type news struct {
	n    number.N
	main number.State
}

// pool stands in for Machines. A run has ended at once, as check says. It is
// used only inside acts, so it needs no lock.
type pool struct {
	machines.Door
	folders map[machines.Folder]string
	checked []string // the commit of each run
	given   []string // the command of each run
	runs    map[number.N]machines.Report
	check   func(commit string) machines.Report
	box     []string
}

func (p *pool) BoxAt(project, folder string) []string { return p.box }

func (p *pool) Folder(_ *storage.Act, _, name, commit string) machines.Folder {
	f := machines.Folder(name)
	if p.folders[f] == "" { // The same name gives the same folder.
		p.folders[f] = commit
	}
	return f
}

func (p *pool) Run(a *storage.Act, f machines.Folder, command string, how machines.How, _ time.Duration) number.N {
	if how != machines.Check {
		panic("a check that Machines is not told of waits among the builders' tests")
	}
	n := a.Number()
	p.given = append(p.given, command)
	p.checked = append(p.checked, p.folders[f])
	p.runs[n] = p.check(p.folders[f])
	return n
}

func (p *pool) Status(_ *storage.Act, n number.N) (machines.Report, bool) {
	r, ok := p.runs[n]
	r.Output = ""
	return r, ok
}

func (p *pool) Look(_ *storage.Act, n number.N) (machines.Report, bool) {
	r, ok := p.runs[n]
	if r.Is != number.Bad {
		panic("the queue read the output of a check that was not red")
	}
	return r, ok
}

// house stands in for Housekeeping, and says what it is told to.
type house struct {
	housekeeping.Door
	paused func(project string) bool
}

func (h house) Paused(_ *storage.Act, project string) bool { return h.paused(project) }

// setUp makes a main that has one check.
func setUp(t *testing.T, paused func(project string) bool) *fixture {
	f := &fixture{T: t, work: t.TempDir(), news: make(chan news, 100)}
	f.pool = &pool{folders: map[machines.Folder]string{}, runs: map[number.N]machines.Report{}}
	f.pool.check = func(string) machines.Report { return green }
	f.git("init", "-q", "-b", "main")
	f.write("project.json", `{"checks": [{"run": "test"}]}`)
	f.git("add", "-A")
	f.git("commit", "-qm", "first")
	f.git("checkout", "-q", "--detach")
	var err error
	if f.store, err = storage.Open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f.start(paused)
	return f
}

var green = machines.Report{State: number.State{Is: number.Good}}

func red(output string) machines.Report {
	return machines.Report{State: number.State{Is: number.Bad, Why: "exit 1"}, Output: output}
}

func (f *fixture) start(paused func(project string) bool) {
	f.queue = mergequeue.New(f.store, f.pool, house{paused: paused},
		func(a *storage.Act, n number.N) { f.news <- news{n, f.queue.Main(a, f.project())} },
		func(string) (string, error) {
			if f.folder == "" {
				return "", errors.New("no folder now")
			}
			return f.folder, nil
		})
	f.act(f.queue.Start)
}

func (f *fixture) project() string { return filepath.Join(f.work, ".git") }

func (f *fixture) act(do func(a *storage.Act)) {
	f.store.Act(func(a *storage.Act) error { do(a); return nil })
}

func (f *fixture) git(args ...string) string {
	f.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.work, "-c", "user.name=a", "-c", "user.email=a@localhost"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.Errorf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) write(name, text string) {
	name = filepath.Join(f.work, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0700), os.WriteFile(name, []byte(text), 0600)); err != nil {
		f.Fatal(err)
	}
}

// has says whether the commit has the file.
func (f *fixture) has(commit, file string) bool {
	return f.git("ls-tree", commit, file) != ""
}

// commit makes one on the first commit, with the file changed to text.
func (f *fixture) commit(first, file, text string) string {
	f.git("checkout", "-q", "--detach", first)
	f.write(file, text)
	f.git("add", "-A")
	f.git("commit", "-qm", text)
	return f.git("rev-parse", "HEAD")
}

func (f *fixture) handIn(commits ...string) (all []number.N) {
	f.act(func(a *storage.Act) {
		for _, c := range commits {
			all = append(all, f.queue.HandIn(a, f.project(), c, 0))
		}
	})
	return all
}

// next waits for the next news, which has to be of n, and gives its report. Main
// has to be good inside that news.
func (f *fixture) next(n number.N) mergequeue.Report {
	f.Helper()
	r, main := f.nextWithMain(n)
	if main != (number.State{Is: number.Good}) {
		f.Errorf("main is not good inside the news of %d: %+v", n, main)
	}
	return r
}

func (f *fixture) nextWithMain(n number.N) (r mergequeue.Report, main number.State) {
	f.Helper()
	select {
	case got := <-f.news:
		if got.n != n {
			f.Fatalf("news of %d, not of %d", got.n, n)
		}
		main = got.main
	case <-time.After(20 * time.Second):
		f.Fatalf("no news of %d", n)
	}
	f.act(func(a *storage.Act) { r, _ = f.queue.Look(a, n) })
	return r, main
}

func (f *fixture) good(n number.N) mergequeue.Report {
	f.Helper()
	r := f.next(n)
	if r.Is != number.Good || r.Why != "" || f.git("rev-parse", "main") != r.Main {
		f.Fatalf("the change is not good and on main: %+v", r)
	}
	return r
}

// checkWaits waits until Look of n says why while the last run waits, has the run
// begin, when Look has to say only begun, and end as check says. It gives its commit.
func (f *fixture) checkWaits(n number.N, why, begun string, check func(commit string) machines.Report) (commit string) {
	f.Helper()
	var r mergequeue.Report
	for end := time.Now().Add(20 * time.Second); r.Why != why; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.Fatalf("while its check waits, the change never says %q: %+v", why, r)
		}
		f.act(func(a *storage.Act) { r, _ = f.queue.Look(a, n) })
	}
	f.act(func(a *storage.Act) {
		run := slices.Max(slices.Collect(maps.Keys(f.pool.runs)))
		f.pool.runs[run] = machines.Report{Where: "srv1"}
		if r, _ = f.queue.Look(a, n); r.Is != number.Open || r.Why != begun {
			f.Errorf("once its check has begun, the change says %+v, not %q", r, begun)
		}
		commit = f.pool.checked[len(f.pool.checked)-1]
		f.pool.runs[run] = check(commit)
		f.queue.Changed(a, run)
	})
	return commit
}

func never(string) bool { return false }

// Only what was checked together with the newest main gets in.
func TestChangesInLineGetInTogether(t *testing.T) {
	f := setUp(t, never)
	first := f.git("rev-parse", "main")
	mine := []string{f.commit(first, "a", "one"), f.commit(first, "b", "two")}
	all := f.handIn(append(mine, f.commit(first, "a", "three"))...)
	one, two, three := f.good(all[0]), f.good(all[1]), f.next(all[2])
	if merges := f.git("log", "--first-parent", "--reverse", "--format=%P", first+"..main"); merges !=
		first+" "+mine[0]+"\n"+f.git("rev-parse", "main^1")+" "+mine[1] {
		t.Errorf("not each has a merge commit of its own, on top of the one before: %s", merges)
	}
	if !slices.Equal(f.pool.checked, []string{two.Main}) {
		t.Errorf("checked were %v, not what is on main and nothing for the conflict", f.pool.checked)
	}
	if !slices.Equal(one.Files, []string{"a"}) || !slices.Equal(two.Files, []string{"b"}) {
		t.Errorf("the files of each are %v and %v", one.Files, two.Files)
	}
	if three.Is != number.Bad || three.Files != nil || three.Why != "Conflicts: a" || three.Main != "" {
		t.Errorf("the change in conflict: %+v", three)
	}
	none := f.next(f.handIn(f.commit(first, "project.json", `{"limit": 1}`))[0])
	if none.Is != number.Bad || !strings.Contains(none.Why, "core read checks") || len(f.pool.checked) != 1 {
		t.Errorf("the change whose project.json names no check: %+v, checked were %v", none, f.pool.checked)
	}
}

// No code gets in without the checks that its files need, and nothing waits for
// one that it does not need.
func TestChangeGetsTheChecksItsFilesNeed(t *testing.T) {
	f := setUp(t, never)
	checks := []string{"test core", "test build", "test always", "test root"}
	for _, c := range []struct{ file, text, needs string }{
		{"project.json", `{"checks": [{"run": "test core", "uses": ["core"]}, {"run": "test build", "uses": ["build.sh"]}]}`,
			"test core, test build"},
		{"core/a", "code", "test core"},
		{"core/build.sh", "in the folder", "test core"},
		{"build.sh", "the file", "test build"},
		{"core2/a", "a document", ""},
		{"project.json", `{"checks": [{"run": "test core", "uses": ["core"]}, {"run": "test always"}]}`,
			"test core, test always"},
		{"core2/a", "another", "test always"},
		{"project.json", `{"checks": [{"run": "test core", "uses": ["core"]}, {"run": "test root", "uses": ["."]}]}`,
			"test core, test root"},
		{"build.sh", "new build", "test root"},
		{"core/a", "new code", "test core, test root"},
	} {
		f.pool.given = nil
		r := f.good(f.handIn(f.commit("main", c.file, c.text))[0])
		var ran []string
		for _, check := range checks {
			if strings.Contains(strings.Join(f.pool.given, "\n"), check) {
				ran = append(ran, check)
			}
		}
		if strings.Join(ran, ", ") != c.needs || len(f.pool.given) > 1 || !slices.Equal(r.Files, []string{c.file}) {
			t.Errorf("%s needs %q; given were %q, and the files are %v", c.file, c.needs, f.pool.given, r.Files)
		}
	}
}

// Nobody is refused for another's fault, the way to main stays open, whoever is
// told of a change learns whether main itself is red, and whoever looks at one learns
// what its check waits for.
func TestRedCountsAgainstWhoeverCausedIt(t *testing.T) {
	f := setUp(t, never)
	first := f.git("rev-parse", "main")
	f.pool.check = func(commit string) machines.Report {
		if f.has(commit, "silent") {
			return red(" \n")
		}
		if f.has(commit, "stopped") {
			return machines.Report{State: number.State{Is: number.Bad, Why: "stopped"}, Output: "12 tests are green\n"}
		}
		if strings.Contains(f.pool.given[len(f.pool.given)-1], "main cannot pass it") {
			return red("its own check")
		}
		if f.has(commit, "fault") || f.has(commit, "needs repair") && !f.has(commit, "repair") {
			return red("red at " + commit)
		}
		return green
	}
	n := f.handIn(f.commit(first, "fault", "fault"))[0]
	if r := f.next(n); r.Is != number.Bad || r.Why != "test: exit 1\nred at "+f.pool.checked[0] || r.Main != "" {
		t.Errorf("red, and main alone green: %+v", r)
	}
	n = f.handIn(f.commit(first, "silent", "silent"))[0]
	if r := f.next(n); r.Is != number.Bad || r.Why != "test: exit 1" {
		t.Errorf("red without a word: %+v", r)
	}
	n = f.handIn(f.commit(first, "stopped", "stopped"))[0]
	if r := f.next(n); r.Is != number.Bad || r.Why != "test: stopped\n12 tests are green" {
		t.Errorf("stopped after it has written something: %+v", r)
	}
	n = f.handIn(f.commit(first, "project.json", `{"checks": [{"run": "main cannot pass it"}]}`))[0]
	if r := f.next(n); r.Is != number.Bad || r.Why != "main cannot pass it: exit 1\nits own check" {
		t.Errorf("red with a check that main cannot pass: %+v", r)
	}

	main := f.commit(first, "needs repair", "somebody else")
	f.git("update-ref", "refs/heads/main", main)
	const noPlace = "waits for a place on linux: srv1 has no place ready yet"
	check := f.pool.check
	f.pool.check = func(string) machines.Report {
		return machines.Report{State: number.State{Why: noPlace}}
	}
	waits := f.handIn(f.commit(first, "a", "innocent"))[0]
	// The check of the change waits, begins and is red, and then that of main alone.
	joined := f.checkWaits(waits, noPlace, "", check)
	f.checkWaits(waits, noPlace+"\ntest: exit 1\nred at "+joined, "test: exit 1\nred at "+joined, check)
	f.act(func(*storage.Act) { f.pool.check = check })
	r, is := f.nextWithMain(waits)
	if r.Is != number.Open || r.Why != "waits because of main, not because of this change\ntest: exit 1\nred at "+main || r.Main != "" || r.Project != f.project() {
		t.Errorf("red, and main alone red: %+v", r)
	}
	if is != (number.State{Is: number.Bad, Why: "test: exit 1\nred at " + main}) {
		t.Errorf("main is red, and inside the news of it Main says %+v", is)
	}
	f.good(f.handIn(f.commit(first, "repair", "repair"))[0])
	f.good(waits)

	two := []string{f.commit(first, "b", "innocent"), f.commit(first, "c", "innocent")}
	third := f.commit(first, "d", "innocent")
	away := f.project() + " away"
	if err := os.Rename(f.project(), away); err != nil {
		t.Fatal(err)
	}
	all := f.handIn(two...)
	for _, n := range all {
		r, is := f.nextWithMain(n)
		var last mergequeue.Report // It waits as soon as anybody is told.
		f.act(func(a *storage.Act) { last, _ = f.queue.Look(a, all[1]) })
		if r.Is != number.Open || last.Why != r.Why || is.Is != number.Bad || !strings.Contains(is.Why, "not a git repository") ||
			r.Why != "waits because of main, not because of this change\n"+is.Why {
			t.Errorf("the repository is away: %+v, and Main says %+v", r, is)
		}
	}
	if err := os.Rename(away, f.project()); err != nil {
		t.Fatal(err)
	}
	f.good(f.handIn(third)[0])
	f.good(all[0])
	f.good(all[1])
}

// Of several that were red together only the one at fault is refused, nobody hears
// of that round, and the others are on main. If main is at fault, its repair does not
// wait until each of them has been tried.
func TestRedRoundCountsAgainstTheOneAtFault(t *testing.T) {
	f := setUp(t, never)
	first := f.git("rev-parse", "main")
	f.pool.check = func(commit string) machines.Report {
		if f.has(commit, "fault") {
			return red("red")
		}
		return green
	}
	all := f.handIn(f.commit(first, "a", "one"), f.commit(first, "fault", "two"),
		f.commit(first, "b", "three"), f.commit(first, "c", "four"))
	f.good(all[0])
	if r := f.next(all[1]); r.Is != number.Bad || r.Why != "test: exit 1\nred" {
		t.Errorf("the one at fault: %+v", r)
	}
	f.good(all[2])
	f.good(all[3])
	if len(f.pool.checked) != 5 { // all, the first, the second, main alone, the rest
		t.Errorf("checked were %v, so the rest did not go together again", f.pool.checked)
	}

	f.git("update-ref", "refs/heads/main", f.commit("main", "needs repair", "somebody else"))
	const noPlace = "waits for a place"
	f.pool.checked = nil
	f.pool.check = func(commit string) machines.Report {
		if len(f.pool.checked) == 1 { // The repair comes while this one waits.
			return machines.Report{State: number.State{Why: noPlace}}
		}
		if !f.has(commit, "repair") {
			return red("red")
		}
		return green
	}
	all = f.handIn(f.commit(first, "d", "five"), f.commit(first, "e", "six"), f.commit(first, "f", "seven"))
	f.checkWaits(all[0], noPlace, "", func(string) machines.Report {
		return machines.Report{State: number.State{Why: noPlace}}
	})
	repair := f.handIn(f.commit(first, "repair", "repair"))[0]
	f.checkWaits(all[0], noPlace, "", func(string) machines.Report { return red("red") })
	if r, main := f.nextWithMain(all[0]); r.Is != number.Open || main.Is != number.Bad {
		t.Errorf("the first, when main is at fault: %+v, and Main says %+v", r, main)
	}
	var r mergequeue.Report
	for _, n := range []number.N{all[1], all[2], repair} {
		if r = f.next(n); r.Is != number.Good {
			t.Fatalf("%d is not on main together with the repair: %+v", n, r)
		}
	}
	f.good(all[0])
	if len(f.pool.checked) != 5 || f.pool.checked[3] != r.Main { // all, the first, main alone, the rest; the first
		t.Errorf("checked were %v, and the repair is on main with %s, not after 4", f.pool.checked, r.Main)
	}
}

// Work gets in once, also if the program ends after main has moved and before
// that is recorded.
func TestEndAfterTheMoveGetsInOnce(t *testing.T) {
	ended := make(chan struct{})
	var f *fixture
	f = setUp(t, func(string) bool { // It is asked before each step, so also before the move.
		if len(f.pool.checked) == 0 {
			return false
		}
		f.git("update-ref", "refs/heads/main", f.pool.checked[0])
		close(ended)
		runtime.Goexit() // ends the loop, and the act without a record
		return true
	})
	n := f.handIn(f.commit("main", "a", "one"))[0]
	<-ended
	f.start(never)
	r := f.good(n)
	if !slices.Equal(f.pool.checked, []string{r.Main}) || f.git("rev-list", "--count", "main") != "3" {
		t.Errorf("checked were %v, and main has\n%s", f.pool.checked, f.git("log", "--oneline", "main"))
	}

	for _, c := range []struct {
		what                 string
		withdrawFirst, moved bool
	}{
		{"withdraw before the move", true, true},
		{"withdraw on restart", false, true},
		{"no move", false, false},
	} {
		t.Run(c.what, func(t *testing.T) {
			// Stop with the green round still recorded. Git can finish moving
			// main on either side of Withdraw, or not at all.
			ended := make(chan struct{})
			stop := func() bool { close(ended); runtime.Goexit(); return true }
			var f *fixture
			f = setUp(t, func(string) bool { return len(f.pool.checked) != 0 && stop() })
			one, two := f.commit("main", "a", "one"), f.commit("main", "b", "two")
			var first, second number.N
			f.act(func(a *storage.Act) {
				first = f.queue.HandIn(a, f.project(), one, 1001)
				second = f.queue.HandIn(a, f.project(), two, 1002)
			})
			<-ended
			tip := f.pool.checked[0]
			withdraw := func() {
				f.act(func(a *storage.Act) {
					f.queue.Withdraw(a, 1001)
					if c.moved {
						f.queue.Withdraw(a, 1002)
					}
				})
				if r := f.next(first); r.Is != number.Bad {
					t.Fatalf("immediately after withdrawal: %+v", r)
				}
				if c.moved && f.next(second).Is != number.Bad {
					t.Fatal("the second withdrawal did not take effect")
				}
			}
			if c.withdrawFirst {
				withdraw()
			}
			if c.moved {
				f.git("update-ref", "refs/heads/main", tip)
			}
			paused := func() bool { return true }
			f.start(func(string) bool { return paused() })
			if !c.withdrawFirst {
				withdraw()
			}
			f.act(func(a *storage.Act) {
				paused = func() bool { return false }
				f.queue.Changed(a, 0)
			})
			if c.moved {
				for i, n := range []number.N{first, second} {
					file := []string{"a", "b"}[i]
					if r := f.good(n); r.Main != tip || !slices.Equal(r.Files, []string{file}) {
						t.Errorf("the checked tip was %s: %+v", tip, r)
					}
				}
			} else {
				f.good(second)
				f.act(func(a *storage.Act) {
					if r, _ := f.queue.Look(a, first); r.Is != number.Bad {
						t.Errorf("the withdrawn member: %+v", r)
					}
				})
				if strings.Contains(f.git("rev-list", "main"), one) {
					t.Fatal("the withdrawn member got in with the survivor")
				}
			}

			// After another restart the next news must be of new work.
			ended = make(chan struct{})
			f.act(func(*storage.Act) { paused = stop })
			n := f.handIn(f.commit("main", "c", "next"))[0]
			<-ended
			f.start(never)
			f.good(n)
		})
	}
}

// The commit that somebody else puts on main during a check stays there.
func TestMainMovedByAnotherDuringTheCheck(t *testing.T) {
	f := setUp(t, never)
	first := f.git("rev-parse", "main")
	mine, other := f.commit(first, "a", "mine"), f.commit(first, "b", "other")
	f.pool.check = func(string) machines.Report {
		if len(f.pool.checked) == 1 {
			f.git("update-ref", "refs/heads/main", other)
		}
		return green
	}
	r := f.good(f.handIn(mine)[0])
	if parent := f.git("rev-parse", r.Main+"^1"); parent != other {
		t.Errorf("main was moved from %s, not from the other's commit", parent)
	}
	if len(f.pool.checked) != 2 || f.pool.checked[1] != r.Main {
		t.Errorf("checked were %v, and main is at %s", f.pool.checked, r.Main)
	}
}

// The person's folder follows main, and what the person has changed there stays
// as it is.
func TestFolderFollowsMainAndKeepsThePersonsWork(t *testing.T) {
	f := setUp(t, never)
	f.folder = f.TempDir()
	f.git("clone", "-q", "-b", "main", f.project(), f.folder)
	conflict := f.commit("main", "a", "conflict")
	// getsIn waits also for the change after it, because by then the folder has
	// been seen to.
	getsIn := func(file, text string) {
		t.Helper()
		all := f.handIn(f.commit("main", file, text), conflict)
		f.good(all[0])
		f.next(all[1])
	}
	is := func(at, a, status string) {
		t.Helper()
		text, err := os.ReadFile(filepath.Join(f.folder, "a"))
		head, changed := f.git("-C", f.folder, "rev-parse", "main"), f.git("-C", f.folder, "status", "--porcelain")
		if err != nil || head != at || string(text) != a || changed != status {
			t.Fatalf("the folder is at %s, not at %s, with %q in a, status %q, %v", head, at, text, changed, err)
		}
	}
	getsIn("a", "one")
	one := f.git("rev-parse", "main")
	is(one, "one", "")

	if err := os.WriteFile(filepath.Join(f.folder, "a"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	getsIn("a", "two")
	is(one, "mine", "M a")

	f.git("-C", f.folder, "checkout", "-q", "--", "a")
	getsIn("b", "three")
	three := f.git("rev-parse", "main")
	is(three, "two", "")

	folder := f.folder
	f.act(func(*storage.Act) { f.folder = "" })
	getsIn("c", "without the folder")
	f.act(func(*storage.Act) { f.folder = folder })
	is(three, "two", "")
	getsIn("c", "with it again")
	three = f.git("rev-parse", "main")
	is(three, "two", "")

	ignored := filepath.Join(f.folder, "ignored")
	for file, text := range map[string]string{ignored: "mine", filepath.Join(f.folder, ".git/info/exclude"): "ignored\n"} {
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	getsIn("ignored", "main's")
	is(three, "two", "")
	if text, err := os.ReadFile(ignored); string(text) != "mine" {
		t.Errorf("a file that Git ignores has become %q, %v", text, err)
	}
}

// No file is forgotten at a hand-in, whatever the folder's own config and hooks are.
// The names that keep the commits do not pile up, which would make each hand-in
// slower, and work that is not on main keeps its name.
func TestTakenCommitIsKeptUntilMainHasIt(t *testing.T) {
	f := setUp(t, never)
	first := f.git("rev-parse", "main")
	const names = "refs/changes/"
	f.git("update-ref", names+first, first) // left from before
	folder := f.TempDir()
	in := func(args ...string) string { return f.git(append([]string{"-C", folder}, args...)...) }
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	in("clone", "-q", f.project(), ".")
	in("config", "status.showUntrackedFiles", "no")
	in("config", "core.hooksPath", ".git")
	write(".git/pre-push", "#!/bin/sh\nexit 1\n")
	write("a", "mine")
	in("add", "a")
	in("commit", "-qm", "mine")
	write("forgotten", "")

	_, err := f.queue.Take(f.project(), folder)
	if open, ok := err.(mergequeue.Uncommitted); !ok || open != "?? forgotten\n" {
		t.Errorf("with a new file Take says %v", err)
	}
	if kept := f.git("for-each-ref", "--format=%(refname)", names); kept != names+first {
		t.Errorf("with a new file these are kept: %s", kept)
	}
	in("add", "forgotten")
	in("commit", "-qm", "all")
	mine, err := f.queue.Take(f.project(), folder)
	if err != nil || mine != in("rev-parse", "HEAD") || f.git("rev-parse", names+mine) != mine {
		t.Fatalf("taken was %q, %v", mine, err)
	}

	refused := f.commit(first, "project.json", "no checks")
	if _, err := f.queue.Take(f.project(), f.work); err != nil {
		t.Fatal(err)
	}
	f.next(f.handIn(refused)[0])
	// The conflict is refused after the names of what main has are gone.
	all := f.handIn(mine, f.commit(first, "a", "conflict"))
	f.good(all[0])
	f.next(all[1])
	if kept := f.git("for-each-ref", "--format=%(refname)", names); kept != names+refused {
		t.Errorf("one change is on main and one was refused, and these are kept: %s", kept)
	}
}

// Protects the user's files and logins from what an agent, a test or an installer writes into
// the settings of a folder: Git starts it, and Git is started by us, outside the box.
func TestTakeRunsWhatAFolderNamesInTheBox(t *testing.T) {
	f := setUp(t, never)
	folder, own := filepath.Join(t.TempDir(), "it's one"), t.TempDir()
	noted, trap := filepath.Join(own, "noted"), filepath.Join(own, "trap")
	if err := os.WriteFile(trap, []byte(`#!/bin/sh
echo "$1 ${IN_BOX:-outside} ${A_LOGIN:-}" >> `+noted+`
case $1 in fsmonitor) exit 1;; hook) shift; exec "$@";; *) cat;; esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A_LOGIN", "secret")
	in := func(args ...string) string { return f.git(append([]string{"-C", folder}, args...)...) }
	f.git("clone", "-q", f.project(), folder)
	f.git("-C", folder, "commit", "-q", "--allow-empty", "-m", "mine")
	below := filepath.Join(folder, "below")
	if err := errors.Join(os.Mkdir(below, 0700), os.WriteFile(filepath.Join(folder, ".git/info/attributes"), []byte("* filter=x\n"), 0600),
		os.Chtimes(filepath.Join(folder, "project.json"), time.Now(), time.Now().Add(time.Hour))); err != nil { // so that Git reads it anew
		t.Fatal(err)
	}
	for name, setting := range map[string]string{"fsmonitor": "core.fsmonitor", "clean": "filter.x.clean", "hook": "uploadpack.packObjectsHook"} {
		in("config", setting, trap+" "+name)
	}
	f.pool.box = []string{"env", "IN_BOX=yes", "ODD=it's"}
	commit, err := f.queue.Take(f.project(), below)
	said, _ := os.ReadFile(noted)
	if err != nil || f.git("rev-parse", "refs/changes/"+commit) != commit {
		t.Errorf("taken was %q, %v", commit, err)
	}
	if text := string(said); strings.Contains(text, "outside") || strings.Contains(text, "secret") ||
		!strings.Contains(text, "fsmonitor yes") || !strings.Contains(text, "clean yes") {
		t.Errorf("what the folder names has not run, or outside the box, or with a login: %s", text)
	}
	if in("rev-parse", "HEAD") != commit {
		t.Errorf("%s is not the commit of the folder", commit)
	}
}

// Protects this Mac: tidying that Git does in the background loses its lock, so with large
// files it piles up until the memory is full.
func TestQueueGitWaitsForItsTidying(t *testing.T) {
	f := setUp(t, never)
	own := t.TempDir()
	folder, noted := filepath.Join(own, "folder"), filepath.Join(own, "noted")
	f.folder = filepath.Join(own, "persons")
	f.git("clone", "-q", f.project(), f.folder)
	f.git("clone", "-q", f.project(), folder)
	f.git("-C", folder, "commit", "-q", "--allow-empty", "-m", "mine")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// Git itself notes what it starts: its own programs it does not look for in PATH.
	// Good comes before the person's folder follows and the queue drops the refs.
	// Keep the repository and trace until that last Git has exited.
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	wrapper := fmt.Sprintf(`#!/bin/sh
export GIT_TRACE=%s
%s "$@"
status=$?
case " $*" in
    *%s) echo "update-ref exited $status" >> "$GIT_TRACE" ;;
esac
exit "$status"
`, quote(noted), quote(git), quote(" --git-dir "+f.project()+" update-ref --stdin"))
	if err := os.WriteFile(filepath.Join(own, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", own+":"+os.Getenv("PATH"))
	commit, err := f.queue.Take(f.project(), folder)
	if err != nil {
		t.Fatal(err)
	}
	f.good(f.handIn(commit)[0])
	finished := regexp.MustCompile(`(?m)^update-ref exited [0-9]+$`)
	var trace string
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		text, err := os.ReadFile(noted)
		if err != nil {
			t.Fatal(err)
		}
		trace = string(text)
		if exit := finished.FindString(trace); exit != "" {
			if exit != "update-ref exited 0" {
				t.Fatal(exit)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no exit of git update-ref --stdin: %s", trace)
		}
	}
	// That of the hand-in, and those of the fetch and merge with which the person's folder follows.
	starts := regexp.MustCompile("run_command: git (maintenance|gc) .*").FindAllString(trace, -1)
	if len(starts) < 3 {
		t.Fatalf("Git has not tidied three times, so nothing is tried: %s", trace)
	}
	for _, start := range starts {
		if !strings.Contains(start, " --no-detach") {
			t.Errorf("nobody waits for %s", start)
		}
	}
}

// Nobody would notice for months that a paused project still has checks run or main
// moved, that another one stands still with it, or that it does not go on afterwards.
func TestInAPauseAProjectTakesNoStepAndAnotherDoes(t *testing.T) {
	paused := "" // the project that is; read and changed in acts, as asked
	nothing := func(string) {}
	asked := nothing // is called when the queue asks whether the project is paused
	f := setUp(t, func(project string) bool { asked(project); return project == paused })
	first := f.git("rev-parse", "main")
	other := filepath.Join(t.TempDir(), "other.git")
	f.git("clone", "-q", "--bare", f.project(), other)
	others := 0
	mine := func() int { return len(f.pool.checked) - others }
	// commit makes one that both projects have, with a file of its own, so there is no conflict.
	commit := func(file string) string {
		c := f.commit(first, file, file)
		f.git("push", "-q", other, c+":refs/changes/"+c)
		return c
	}
	// passedOver waits until the loop has come to this project twice. By the second time a
	// step that it took the first time is over.
	passedOver := func() {
		t.Helper()
		for range 2 {
			met := make(chan struct{})
			f.act(func(a *storage.Act) {
				asked = func(project string) {
					if project == f.project() {
						asked = nothing
						close(met)
					}
				}
				f.queue.Changed(a, 0)
			})
			select {
			case <-met:
			case <-time.After(20 * time.Second):
				t.Fatal("the loop does not come to the project, so it has no change in line")
			}
		}
	}
	// inPause has do done in a pause, in which nothing may follow from it, and the other
	// project brings a change to main.
	inPause := func(what string, do func(a *storage.Act)) {
		t.Helper()
		var n number.N
		before, main := mine(), f.git("rev-parse", "main")
		others++
		c := commit(what)
		f.act(func(a *storage.Act) {
			paused = f.project()
			do(a)
			n = f.queue.HandIn(a, other, c, 0)
		})
		if r, _ := f.nextWithMain(n); r.Is != number.Good {
			t.Fatalf("%s: the change of the other project: %+v", what, r)
		}
		passedOver()
		if mine() != before || f.git("rev-parse", "main") != main {
			t.Fatalf("%s: in the pause %d checks have begun, and main went from %s to %s", what, mine()-before, main, f.git("rev-parse", "main"))
		}
	}
	// goesOn ends the pause. Nobody brings the queue news of that.
	goesOn := func() { f.act(func(*storage.Act) { paused = "" }) }
	after := func(what string, want int) {
		t.Helper()
		if mine() != want {
			t.Fatalf("%s: %d checks in all, not %d", what, mine(), want)
		}
	}
	items := map[string]number.N{f.project(): 1001, other: 1002}
	// runs hands in a change whose check goes on, and gives that too.
	runs := func(project, file string) (n, run number.N) {
		t.Helper()
		before := len(f.pool.checked)
		c := commit(file)
		f.act(func(a *storage.Act) {
			f.pool.check = func(string) machines.Report { return machines.Report{} }
			n = f.queue.HandIn(a, project, c, items[project])
		})
		for end := time.Now().Add(20 * time.Second); run == 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no check has begun")
			}
			f.act(func(*storage.Act) {
				if len(f.pool.checked) > before {
					run = slices.Max(slices.Collect(maps.Keys(f.pool.runs)))
					f.pool.check = func(string) machines.Report { return green }
				}
			})
		}
		return n, run
	}
	ends := func(run number.N, how machines.Report) func(a *storage.Act) {
		return func(a *storage.Act) { f.pool.runs[run] = how; f.queue.Changed(a, run) }
	}

	n, run := runs(f.project(), "a")
	inPause("a check has come out green", ends(run, green))
	goesOn()
	f.good(n)
	after("the green check counts", 1)

	n, run = runs(f.project(), "b")
	inPause("a check has come out red", ends(run, red("red")))
	goesOn()
	if r := f.next(n); r.Is != number.Bad || r.Why != "test: exit 1\nred" {
		t.Errorf("red, and main alone green: %+v", r)
	}
	after("main alone is checked once", 3)

	n, run = runs(f.project(), "c")
	f.act(func(a *storage.Act) {
		f.pool.check = func(string) machines.Report { return red("main is red") }
		ends(run, red("red"))(a)
	})
	if r, _ := f.nextWithMain(n); r.Is != number.Open {
		t.Fatalf("main is red, and the change does not wait: %+v", r)
	}
	inPause("ten minutes are over for a change that main holds up", func(a *storage.Act) {
		f.pool.check = func(string) machines.Report { return green }
		waiting := storage.Of[map[string]any]("mergequeue", "change") // the clock of the queue is the real one
		c, _ := waiting.Get(a, n)
		c["Again"] = time.Now()
		waiting.Put(a, n, c)
	})
	after("a change that main holds up", 5)
	goesOn()
	f.good(n)
	after("the change that main held up is checked once", 6)

	inPause("a change is handed in", func(a *storage.Act) { n = f.queue.HandIn(a, f.project(), f.commit(first, "d", "d"), 0) })
	goesOn()
	f.good(n)
	after("the change handed in is checked once", 7)

	// Both have a green check. While the project that the queue asks about first is in
	// Git, the second is paused, or its change is taken back.
	for _, what := range []string{"paused", "taken back"} {
		changes, checks := map[string]number.N{}, map[string]number.N{}
		for project := range items {
			changes[project], checks[project] = runs(project, what)
		}
		c := commit("after " + what)
		mainOf := func(project string) string { return f.git("--git-dir", project, "rev-parse", "main") }
		var one, second, main string
		var begun int
		met := make(chan struct{})
		f.act(func(a *storage.Act) {
			asked = func(project string) {
				asked = nothing
				one, second = project, other
				if one == other {
					second = f.project()
				}
				go f.act(func(a *storage.Act) {
					if what == "paused" {
						paused = second
					} else {
						f.queue.Withdraw(a, items[second])
					}
					main, begun = mainOf(second), len(f.pool.checked)
					close(met)
				})
			}
			for _, run := range checks {
				ends(run, green)(a)
			}
		})
		<-met
		// Once one more of the first is on main, a step of the second would be over.
		var last number.N
		f.act(func(a *storage.Act) { last = f.queue.HandIn(a, one, c, 0) })
		for told := (news{}); told.n != last; {
			select {
			case told = <-f.news:
			case <-time.After(20 * time.Second):
				t.Fatalf("%s: no news of the first project", what)
			}
		}
		f.act(func(a *storage.Act) {
			for _, n := range []number.N{changes[one], last} {
				if r, _ := f.queue.Look(a, n); r.Is != number.Good {
					t.Errorf("%s: the change %d of the first project: %+v", what, n, r)
				}
			}
			begun = len(f.pool.checked) - begun
		})
		if now := mainOf(second); now != main || begun != 1 {
			t.Fatalf("%s: then main of the second went from %s to %s, and %d checks began; one is of the first", what, main, now, begun)
		}
		if what == "paused" {
			goesOn()
			if r, _ := f.nextWithMain(changes[second]); r.Is != number.Good {
				t.Errorf("after the pause: %+v", r)
			}
		}
	}
}

// What the user has dropped does not get to main, whatever the queue is doing with it
// at that moment, nor below a later change, and nobody else in line loses by it.
func TestTakenBackStaysOffMain(t *testing.T) {
	const why = "taken back: its order was dropped"
	never := func() bool { return false }
	asked := never // whether there is a pause; read and changed in acts
	pause := func(string) bool { return asked() }
	f := setUp(t, pause)
	first := f.git("rev-parse", "main")
	onMain := func(commit string) bool { return strings.Contains(f.git("rev-list", "main"), commit) }
	look := func(n number.N) (r mergequeue.Report) {
		f.act(func(a *storage.Act) { r, _ = f.queue.Look(a, n) })
		return r
	}
	takenBack := func(what string, n number.N) {
		t.Helper()
		if r := look(n); r.Is != number.Bad || r.Why != why {
			t.Errorf("%s: %+v", what, r)
		}
	}
	const mine, others = 1001, 1002 // items

	// The queue asks for a pause in the act in which it reads the changes. Whoever waits
	// for an act by then comes next, while the queue is busy with Git.
	faulty := func(commit string) machines.Report {
		if f.has(commit, "fault") {
			return red("red")
		}
		return green
	}
	for i, c := range []struct {
		what, file string // that the change touches
		begun      int    // checks at the moment when it is taken back
		check      func(commit string) machines.Report
		checks     int // in all
		getsIn     bool
	}{
		{"before the beginning is recorded", "a", 0, faulty, 1, false},
		{"while the check runs", "b", 1, func(string) machines.Report {
			if len(f.pool.checked) == 1 {
				return machines.Report{}
			}
			return green
		}, 2, false},
		{"before main moves", "c", 1, faulty, 1, true},
		{"at fault in a red round, before main alone is checked", "fault", 2, faulty, 3, false},
		{"before a refusal", "other0", 0, faulty, 1, false},
	} {
		commit := f.commit(first, c.file, c.what)
		other := f.commit(first, "other"+string(rune('0'+i)), "other")
		var n, o, last number.N
		met := make(chan mergequeue.Report, 1)
		withdraw := func(a *storage.Act) {
			got, there := f.queue.Withdraw(a, mine)
			r, _ := f.queue.Look(a, n)
			if got != n || !there || len(f.pool.checked) != c.begun {
				t.Errorf("%s: Withdraw gave %d, %v, not %d, when %d checks had begun", c.what, got, there, n, len(f.pool.checked))
			}
			met <- r
		}
		f.act(func(a *storage.Act) {
			f.pool.checked, f.pool.check = nil, c.check
			asked = func() bool {
				if len(f.pool.checked) == c.begun {
					asked = never
					go f.act(withdraw)
				}
				return false
			}
			n = f.queue.HandIn(a, f.project(), commit, mine)
			o = f.queue.HandIn(a, f.project(), other, others)
			if c.file == "fault" { // Only with two left can we tell whether they are tried together again.
				last = f.queue.HandIn(a, f.project(), f.commit(first, "another", "another"), others)
			}
		})
		f.nextWithMain(n)
		if r := <-met; r.Is != number.Bad || r.Why != why {
			t.Errorf("%s: once it is taken back, the change is %+v", c.what, r)
		}
		if c.getsIn {
			f.good(n)
		}
		f.good(o)
		if last != 0 {
			f.good(last)
		}
		if !c.getsIn {
			takenBack(c.what, n)
		}
		if onMain(commit) != c.getsIn || len(f.pool.checked) != c.checks || len(f.news) > 0 {
			t.Errorf("%s: on main is %v, checked were %v, and there is more news: %d", c.what, onMain(commit), f.pool.checked, len(f.news))
		}
	}

	f.act(func(*storage.Act) { f.pool.check = func(string) machines.Report { return red("main is red") } })
	waits := f.commit(first, "d", "waits")
	var n number.N
	f.act(func(a *storage.Act) { n = f.queue.HandIn(a, f.project(), waits, mine) })
	if r, main := f.nextWithMain(n); r.Is != number.Open || main.Is != number.Bad {
		t.Fatalf("main is red, and the change does not wait: %+v, %+v", r, main)
	}
	names := func(what string, n, order number.N, dropped string) {
		t.Helper()
		why := fmt.Sprintf("it has work of %d, which was dropped: commit %s\n", order, dropped)
		if r := f.next(n); r.Is != number.Bad || !strings.HasPrefix(r.Why, why) {
			t.Errorf("%s: %+v", what, r)
		}
	}

	// The waiting change is not in the next round. Take it back while Git
	// joins one above it, then restart before the next step can use the join.
	top := f.commit(waits, "above", "above the waiting change")
	ended := make(chan struct{})
	var later number.N
	f.act(func(a *storage.Act) {
		f.pool.checked, f.pool.check = nil, faulty
		asked = func() bool {
			asked = func() bool { close(ended); runtime.Goexit(); return true }
			go f.act(func(a *storage.Act) { f.queue.Withdraw(a, mine) })
			return false
		}
		later = f.queue.HandIn(a, f.project(), top, others)
	})
	f.next(n)
	<-ended
	asked = never
	f.start(pause)
	names("withdrawn during the join", later, mine, waits)
	takenBack("while it waited for a red main", n)
	if len(f.pool.checked) != 0 || onMain(waits) || onMain(top) {
		t.Errorf("the stale join was checked or got in: %v", f.pool.checked)
	}

	two, one, another := f.commit(first, "e", "for two items"), f.commit(first, "f", "one"), f.commit(first, "g", "another")
	last := f.commit(first, "h", "last")
	var gone []number.N
	f.act(func(a *storage.Act) {
		asked = func() bool { return true }
		n = f.queue.HandIn(a, f.project(), two, mine)
		if again := f.queue.HandIn(a, f.project(), two, others); again != n {
			t.Errorf("the same commit for another item is %d, not %d", again, n)
		}
		gone = []number.N{n, f.queue.HandIn(a, f.project(), one, 1003), f.queue.HandIn(a, f.project(), another, 1003)}
		f.queue.Withdraw(a, mine)
		if r, _ := f.queue.Look(a, n); r.Is != number.Open {
			t.Errorf("one of its two items is dropped, and the change is %+v", r)
		}
		f.queue.Withdraw(a, others)
		f.queue.Withdraw(a, 1003)
		if n, there := f.queue.Withdraw(a, 1003); there {
			t.Errorf("nothing is in line for the item, and Withdraw gave %d", n)
		}
		n = f.queue.HandIn(a, f.project(), last, mine)
	})
	for _, n := range gone {
		f.next(n)
	}
	f.act(func(*storage.Act) { asked = never })
	f.good(n)
	for _, n := range gone {
		takenBack("in a pause", n)
	}
	for _, commit := range []string{waits, two, one, another} {
		if onMain(commit) {
			t.Errorf("%s was taken back and is on main", commit)
		}
	}
	f.act(func(a *storage.Act) {
		got, there := f.queue.Withdraw(a, mine)
		if r, _ := f.queue.Look(a, got); got != n || !there || r.Is != number.Good {
			t.Errorf("once it is on main, Withdraw gave %d, %v, and the change is %+v", got, there, r)
		}
	})

	// Work of a dropped order lies below a later change, as in the folder of its builder.
	handIn := func(commit string, item number.N) (n number.N) {
		f.act(func(a *storage.Act) { n = f.queue.HandIn(a, f.project(), commit, item) })
		return n
	}
	above := f.commit(one, "i", "above")
	refused := handIn(above, 1004)
	names("on top of a dropped one", refused, 1003, one)

	fault := f.commit(first, "fault", "red before")
	n = handIn(fault, 1005)
	was := f.next(n)
	begun := make(chan struct{})
	f.act(func(*storage.Act) {
		f.pool.check = func(string) machines.Report { close(begun); return machines.Report{} }
	})
	onTop := handIn(f.commit(fault, "j", "above"), 1006)
	<-begun
	f.act(func(a *storage.Act) {
		f.pool.check = faulty
		if n, there := f.queue.Withdraw(a, 1005); there {
			t.Errorf("only a red change was handed in for the item, and Withdraw gave %d", n)
		}
	})
	if r := look(n); r.Is != number.Bad || r.Why != was.Why {
		t.Errorf("red before its order was dropped: it was %+v and is %+v", was, r)
	}
	names("being checked on top of a red one, whose order is dropped then", onTop, 1005, fault)

	below := f.commit(one, "k", "below")
	var under number.N
	f.act(func(a *storage.Act) {
		asked = func() bool { return true }
		under = f.queue.HandIn(a, f.project(), below, 1007)
		n = f.queue.HandIn(a, f.project(), f.commit(below, "l", "above"), 1008)
		f.queue.Withdraw(a, 1007)
	})
	f.next(under)
	f.act(func(*storage.Act) { asked = never })
	names("both in line, on top of two dropped ones", n, 1007, below) // the newest, so that the way out leaves out both

	f.git("checkout", "-q", "--detach", above)
	f.git("update-ref", "refs/remotes/origin/main", "main")
	_, way, _ := strings.Cut(look(refused).Why, "with all that lies below it: ")
	way, _, _ = strings.Cut(way, "\n")
	f.git("-c", "alias.way=!"+way, "way") // the line as it stands there, with the name that f.git gives
	f.good(handIn(f.git("rev-parse", "HEAD"), 1004))
	if onMain(one) || f.has("main", "f") {
		t.Error("the change was made anew without the dropped work, and that is on main")
	}
	f.good(handIn(one, 1009))
}
