package commands_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"core/agents"
	"core/commands"
	"core/documents"
	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/projects"
	"core/storage"
	"core/tracker"
)

type handedIn struct {
	N               number.N
	Project, Commit string
	State           number.State
	Item            number.N
}

var testChanges = storage.Of[handedIn]("test", "change")

// called notes in a file that a door was called, which stays also when the act is
// not recorded.
func called(file string) {
	if err := os.WriteFile(file, nil, 0600); err != nil {
		panic(err)
	}
}

type queueOfTest struct {
	mergequeue.Door
	called string
}

func (q queueOfTest) Take(project, folder string) (string, error) {
	hold := filepath.Join(project, "hold")
	if exists(hold) {
		called(filepath.Join(project, "taking"))
		for exists(hold) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return q.Door.Take(project, folder)
}

func (q queueOfTest) HandIn(a *storage.Act, project, commit string, item number.N) number.N {
	called(q.called)
	n := a.Number()
	testChanges.Put(a, n, handedIn{N: n, Project: project, Commit: commit, Item: item})
	return n
}

// Withdraw leaves a change in line whose commit was handed in for another item too.
func (q queueOfTest) Withdraw(a *storage.Act, item number.N) (last number.N, there bool) {
	all := testChanges.All(a)
	for _, c := range all {
		if c.Item != item || c.State.Is == number.Bad {
			continue
		}
		last = c.N
		if c.State.Is == number.Open && !slices.ContainsFunc(all, func(d handedIn) bool { return d.Commit == c.Commit && d.Item != item }) {
			c.State.Is = number.Bad
			testChanges.Put(a, c.N, c)
		}
	}
	return last, last != 0
}

func (q queueOfTest) Look(a *storage.Act, n number.N) (mergequeue.Report, bool) {
	c, ok := testChanges.Get(a, n)
	return mergequeue.Report{State: c.State}, ok
}

// notedTracker is the Tracker, but it notes calls to Pass, and List knows no time.
type notedTracker struct {
	tracker.Door
	called string
}

func (t notedTracker) List(a *storage.Act, project string) []tracker.Item {
	list := t.Door.List(a, project)
	for i := range list {
		list[i].Since = time.Time{}
	}
	return list
}

func (t notedTracker) Pass(a *storage.Act, n number.N, by, to, text string, after tracker.After, effort agents.Effort) error {
	called(t.called)
	return t.Door.Pass(a, n, by, to, text, after, effort)
}

// oneProject has every folder that is called below.
type oneProject struct {
	projects.Door
	project string
}

func (o oneProject) Of(folder string) (string, error) {
	if filepath.Base(folder) != "below" {
		return "", errors.New(folder + " belongs to no project.")
	}
	return o.project, nil
}

// noFolder is for projects whose charter no test asks for.
func noFolder(string) (string, error) { return "", errors.New("no folder") }

// handInParts has the real Tracker: what it keeps of an item that came back decides
// where the next hand-in sends it.
func handInParts(home string) commands.Parts {
	file := filepath.Join(home, "called")
	p := commands.Parts{Agents: anyAgent{project: filepath.Join(home, "project.git"), heard: filepath.Join(home, "heard")}, Queue: queueOfTest{mergequeue.New(nil, noBox{}, nil, nil, nil), file},
		Documents: documents.New(noFolder),
		Projects:  oneProject{project: filepath.Join(home, "project.git")}}
	p.Tracker = notedTracker{called: file, Door: tracker.New(nil, p.Agents, p.Documents,
		func(a *storage.Act, n number.N) (number.State, bool) {
			if item, ok := p.Tracker.Look(a, n); ok {
				return item.State, true
			}
			change, ok := p.Queue.Look(a, n)
			return change.State, ok
		},
		func(*storage.Act, number.N) (tracker.Change, bool) { return tracker.Change{}, false })}
	return p
}

// noBox stands in for Machines, which the queue asks for a box when it takes a commit.
type noBox struct{ machines.Door }

func (noBox) BoxAt(string, string) []string { return nil }

// No work is lost at a hand-in: what is not committed is named, an item waits for
// exactly the commit that was handed in last, and no change is in line for which
// nobody waits. A second commit does not end a finding without its reviewer, also
// if the first one came back and another builder hands in. The orders come from
// somebody who sets nothing: he is person, and his folder says which project.
func TestHandInTiesTheItemToTheCommit(t *testing.T) {
	p := newProgram(t, handInParts)
	folder, project := t.TempDir(), filepath.Join(p.home, "project.git")
	git := func(words ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@localhost"}, words...)...)
		cmd.Dir = folder
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", words, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(name string) string {
		t.Helper()
		write(name)
		git("add", name)
		git("commit", "-q", "-m", name)
		return git("rev-parse", "HEAD")
	}
	expect := func(want answer, text string, words ...string) {
		t.Helper()
		if got := receive(t, p.call(text, words...)); got != want {
			t.Fatalf("core %v answered %+v, not %+v", words, got, want)
		}
	}
	git("init", "-q", "--bare", project)
	git("init", "-q")
	first := commit("one")
	p.start(t)
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	enter := func(folder string) {
		t.Helper()
		if err := os.Chdir(folder); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Chdir(before) })
	below := filepath.Join(folder, "below") // Git does not see it, because it is empty
	if err := os.Mkdir(below, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_PROJECT", "")
	t.Setenv("CORE_AGENT", "")
	enter(folder)
	here, err := os.Getwd() // macOS has another name for a temporary folder
	if err != nil {
		t.Fatal(err)
	}
	expect(answer{here + " belongs to no project. Go to the project's folder and say core open there.\n", 1}, "lost", "open", "builder-1")
	enter(below)
	expect(answer{"1\n", 0}, "his order", "open", "builder-1")
	expect(answer{"2\n", 0}, "his next order, which is not his yet", "open", "builder-1", "after", "1")
	enter(folder)
	t.Setenv("CORE_AGENT", "builder-1")

	write("forgotten")
	expect(answer{"Not committed, nothing was handed in:\n?? forgotten\n", 1}, "report", "hand-in")
	if _, err := os.Stat(filepath.Join(p.home, "called")); !os.IsNotExist(err) {
		t.Errorf("with an uncommitted file HandIn or Pass was called (%v)", err)
	}
	if err := os.Remove(filepath.Join(folder, "forgotten")); err != nil {
		t.Fatal(err)
	}

	expect(answer{"Nothing was handed in: There is no item 99.\n", 1}, "report", "hand-in", "99")
	expect(answer{"1: done after 3\n", 0}, "first report", "hand-in")
	second := commit("two")
	expect(answer{"1: done after 4\n", 0}, "second report\n", "hand-in")

	t.Setenv("CORE_AGENT", "builder-2") // with no item of his own
	expect(answer{"5\n", 0}, "an order for somebody else", "open", "tester", "after", "4")
	since := time.Time{}.Local().Format("2 Jan 2006 15:04")
	expect(answer{"Nothing was handed in: builder-2 has no open item. If one that you passed on is meant, say so with core hand-in N:\n" +
		"5 with tester since " + since + ", after 4: an order for somebody else\n", 1}, "report", "hand-in")
	expect(answer{"5: reviewer after 6\n", 0}, "correction", "hand-in", "5", "reviewer")
	third := commit("three")
	expect(answer{"5: reviewer after 7\n", 0}, "better correction", "hand-in", "5")

	// records does one act on what the program has recorded, while it does not run.
	records := func(do func(a *storage.Act, tracker tracker.Door)) {
		t.Helper()
		p.end()
		store, err := storage.Open(p.home)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		store.Act(func(a *storage.Act) error { do(a, handInParts(p.home).Tracker); return nil })
	}
	red := number.State{Is: number.Bad, Why: "red: TestX"}
	records(func(a *storage.Act, tracker tracker.Door) {
		testChanges.Put(a, 7, handedIn{7, project, third, red, 5})
		tracker.Changed(a, 7)
	})
	p.start(t)
	expect(answer{"5: builder-3\n", 0}, "please go on", "pass", "5", "builder-3")
	t.Setenv("CORE_AGENT", "builder-3")
	expect(answer{"5: reviewer after 8\n", 0}, "mended", "hand-in")
	for _, order := range []string{"one order", "another"} {
		receive(t, p.call(order, "open", "builder-3"))
	}
	if a := receive(t, p.call("report", "hand-in")); a.exit != 1 || !strings.HasPrefix(a.text, "Nothing was handed in. Say which item is meant") {
		t.Errorf("a hand-in that can mean two items gave %+v", a)
	}

	records(func(a *storage.Act, tracker tracker.Door) {
		// Not three: the one that the Tracker refused is not there.
		want := []handedIn{{3, project, first, number.State{}, 1}, {4, project, second, number.State{}, 1},
			{6, project, second, number.State{}, 5}, {7, project, third, red, 5}, {8, project, third, number.State{}, 5}}
		if got := testChanges.All(a); !reflect.DeepEqual(got, want) {
			t.Errorf("handed in: %+v, not %+v", got, want)
		}
		git("--git-dir", project, "cat-file", "-e", third) // or the queue could not find it
		i, _ := tracker.Look(a, 1)
		if i.Opener != "person" || i.With != "done" || !strings.HasSuffix(i.Text, "second report") || !reflect.DeepEqual(i.After.Numbers, []number.N{4}) {
			t.Errorf("the item is %+v", i)
		}
		testChanges.Put(a, 8, handedIn{8, project, third, number.State{Is: number.Good}, 5})
		tracker.Changed(a, 8)
		if i, _ = tracker.Look(a, 5); i.With != "reviewer" || len(i.After.Numbers) > 0 || i.State.Is != number.Open {
			t.Errorf("the finding is %+v", i)
		}
		testChanges.Put(a, 4, handedIn{4, project, second, number.State{Is: number.Good}, 1})
		tracker.Changed(a, 4)
	})

	p.start(t) // whoever typed the number of another project's item sees it
	t.Setenv("CORE_AGENT", "stranger")
	expect(answer{"11\n", 0}, "an order", "open", "builder-9")
	t.Setenv("CORE_AGENT", "builder-9")
	expect(answer{"11: done after 12, in the project /another/project.git\n", 0}, "report", "hand-in", "11")

	// Whoever drops an item reads what becomes of its change.
	t.Setenv("CORE_AGENT", "coordinator-1")
	expect(answer{"Nothing was passed: 5 waits for 5\n", 1}, "not needed", "pass", "5", "dropped", "after", "5")
	expect(answer{"5: dropped; its change 8 is on main already\n", 0}, "not needed", "pass", "5", "dropped")
	ended := receive(t, p.call("", "read", "1"))
	expect(answer{"Nothing was passed: 1 is done; its change 4 is on main already\n", 1}, "not needed", "pass", "1", "dropped")
	expect(answer{"Nothing was passed: 1 is done\n", 1}, "go on", "pass", "1", "builder-1")
	if after := receive(t, p.call("", "read", "1")); after != ended {
		t.Errorf("the refused drop changed %+v to %+v", ended, after)
	}
	drop := func(want string, handIn bool, words ...string) {
		t.Helper()
		item := strings.TrimSpace(receive(t, p.call("an order", "open", "builder-9")).text)
		change := ""
		if handIn {
			a := receive(t, p.call("report", "hand-in", item))
			_, change, _ = strings.Cut(strings.TrimSpace(a.text), " after ")
		}
		want = strings.NewReplacer("ITEM", item, "CHANGE", change).Replace(want)
		expect(answer{want + "\n", 0}, "not needed", append([]string{"pass", item, "dropped"}, words...)...)
	}
	drop("ITEM: dropped", false)
	drop("ITEM: dropped; its change CHANGE stays in line, because it was handed in for another item too", true)
	commit("four")
	drop("ITEM: dropped after 27 Dec 2099 09:40; a change that was handed in for it is not taken back then", true, "after", "2099-12-27", "09:40")
	commit("five")
	drop("ITEM: dropped, and its change CHANGE is taken back", true)

	// The commit belongs to the order the builder had when Take began, not its replacement.
	expect(answer{"20\n", 0}, "first job", "open", "builder-4")
	t.Setenv("CORE_AGENT", "builder-4")
	commit("for-20")
	hold := filepath.Join(project, "hold")
	called(hold)
	handingIn := p.call("report for the first job", "hand-in")
	taking := filepath.Join(project, "taking")
	for end := time.Now().Add(20 * time.Second); !exists(taking); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Take did not begin")
		}
	}
	t.Setenv("CORE_AGENT", "coordinator-1")
	expect(answer{"20: dropped\n", 0}, "not needed", "pass", "20", "dropped")
	expect(answer{"21\n", 0}, "unrelated job", "open", "builder-4")
	replacement := receive(t, p.call("", "read", "21"))
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, handingIn); got != (answer{"Nothing was handed in: builder-4's open item changed from 20 to 21.\n", 1}) {
		t.Errorf("hand-in for the dropped job answered %+v", got)
	}
	if got := receive(t, p.call("", "read", "21")); got != replacement {
		t.Errorf("the hand-in changed %+v to %+v", replacement, got)
	}
	expect(answer{"There is no 22.\n", 1}, "", "read", "22")
}
