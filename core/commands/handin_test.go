package commands_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"core/commands"
	"core/mergequeue"
	"core/number"
	"core/storage"
	"core/tracker"
)

type handedIn struct {
	N               number.N
	Project, Commit string
}

var (
	testChanges = storage.Of[handedIn]("test", "change")
	testItems   = storage.Of[tracker.Item]("test", "item")
)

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

func (q queueOfTest) HandIn(a *storage.Act, project, commit string) number.N {
	called(q.called)
	n := a.Number()
	testChanges.Put(a, n, handedIn{n, project, commit})
	return n
}

func (q queueOfTest) Look(a *storage.Act, n number.N) (mergequeue.Report, bool) {
	_, ok := testChanges.Get(a, n)
	return mergequeue.Report{}, ok // still in line
}

// trackerOfTest keeps items as the Tracker does, but nothing it waits for ever comes.
type trackerOfTest struct {
	tracker.Door
	called string
}

func (t trackerOfTest) Open(a *storage.Act, project, by, to, text string, after tracker.After) number.N {
	n := a.Number()
	testItems.Put(a, n, tracker.Item{N: n, Project: project, From: by, With: to, Text: text, After: after})
	return n
}

func (t trackerOfTest) List(a *storage.Act, project string) []tracker.Item {
	called(t.called)
	return testItems.All(a)
}

func (t trackerOfTest) Look(a *storage.Act, n number.N) (tracker.Item, bool) {
	return testItems.Get(a, n)
}

func (t trackerOfTest) Pass(a *storage.Act, n number.N, by, to, text string, after tracker.After) error {
	called(t.called)
	i, ok := testItems.Get(a, n)
	if !ok {
		return errors.New("There is no such item.")
	}
	i.From, i.With, i.Text, i.After = by, to, text, after
	testItems.Put(a, n, i)
	return nil
}

// No work is lost at a hand-in: what is not committed is named, an item waits for
// exactly the commit that was handed in last, and no change is in line for which
// nobody waits. A second commit does not end a finding without its reviewer.
func TestHandInTiesTheItemToTheCommit(t *testing.T) {
	const project = "/some/project.git"
	p := newProgram(t, func(home string) commands.Parts {
		file := filepath.Join(home, "called")
		return commands.Parts{Agents: noAgents{}, Documents: anyRole{},
			Queue: queueOfTest{called: file}, Tracker: trackerOfTest{called: file}}
	})
	folder := t.TempDir()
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
	git("init", "-q")
	first := commit("one")
	p.start(t)
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(folder); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(before) })
	t.Setenv("CORE_PROJECT", project)
	t.Setenv("CORE_AGENT", "person")
	expect(answer{"1\n", 0}, "his order", "open", "builder-1")
	expect(answer{"2\n", 0}, "his next order, which is not his yet", "open", "builder-1", "after", "1")
	t.Setenv("CORE_AGENT", "builder-1")

	write("forgotten")
	expect(answer{"Not committed, nothing was handed in:\n?? forgotten\n", 1}, "report", "hand-in")
	if _, err := os.Stat(filepath.Join(p.home, "called")); !os.IsNotExist(err) {
		t.Errorf("with an uncommitted file the queue or the Tracker was called (%v)", err)
	}
	if err := os.Remove(filepath.Join(folder, "forgotten")); err != nil {
		t.Fatal(err)
	}

	expect(answer{"Nothing was handed in: There is no such item.\n", 1}, "report", "hand-in", "99")
	expect(answer{"1: done after 3\n", 0}, "first report", "hand-in")
	second := commit("two")
	expect(answer{"1: done after 4\n", 0}, "second report\n", "hand-in")

	t.Setenv("CORE_AGENT", "builder-2") // with no item of his own
	expect(answer{"5\n", 0}, "an order for somebody else", "open", "tester", "after", "4")
	since := time.Time{}.Local().Format("2 Jan 15:04")
	expect(answer{"Nothing was handed in: builder-2 has no open item. If one that you passed on is meant, say so with core hand-in N:\n" +
		"5 with tester since " + since + ", after 4: an order for somebody else\n", 1}, "report", "hand-in")
	expect(answer{"5: reviewer after 6\n", 0}, "correction", "hand-in", "5", "reviewer")
	third := commit("three")
	expect(answer{"5: reviewer after 7\n", 0}, "better correction", "hand-in", "5")

	p.end()
	store, err := storage.Open(p.home)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.Act(func(a *storage.Act) error {
		// Not three: the one that the Tracker refused is not there.
		want := []handedIn{{3, project, first}, {4, project, second}, {6, project, second}, {7, project, third}}
		if got := testChanges.All(a); !reflect.DeepEqual(got, want) {
			t.Errorf("handed in: %+v, not %+v", got, want)
		}
		i, _ := testItems.Get(a, 1)
		if i.With != "done" || i.Text != "second report\n" || !reflect.DeepEqual(i.After.Numbers, []number.N{4}) {
			t.Errorf("the item is %+v", i)
		}
		i, _ = testItems.Get(a, 5)
		if i.With != "reviewer" || !reflect.DeepEqual(i.After.Numbers, []number.N{7}) {
			t.Errorf("the finding is %+v", i)
		}
		return nil
	})
}
