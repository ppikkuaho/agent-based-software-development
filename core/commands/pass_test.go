package commands_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// anyAgent knows every agent, stranger of another project, and lets each hear all.
// All that was heard is in the file heard.
type anyAgent struct {
	agents.Door
	project, heard string
}

func (x anyAgent) Look(_ *storage.Act, name string) (agents.Report, bool) {
	role, _, _ := strings.Cut(name, "-")
	if name == "builder-1" {
		return agents.Report{Project: x.project, Role: role, Effort: "medium"}, true
	}
	if name == "stranger" {
		return agents.Report{Project: "/another/project.git"}, true
	}
	return agents.Report{Project: x.project, Role: role}, name != "bilder"
}

func (anyAgent) Knows(_ *storage.Act, _, who string) bool { return who != "bilder" }

func (x anyAgent) Tell(_ *storage.Act, _, _, who, text string, _ agents.Effort) string {
	before, _ := os.ReadFile(x.heard)
	if err := os.WriteFile(x.heard, append(before, who+" hears: "+text+"\n"...), 0600); err != nil {
		panic(err)
	}
	return who
}

type notedProjects struct {
	projects.Door
	updated string
}

func (notedProjects) List() []projects.Project {
	return []projects.Project{{Name: "/some/project.git", Folder: "/some/folder", Away: "is not there now"}}
}

func (p notedProjects) UpdateFile() { called(p.updated) }

type noChanges struct{ mergequeue.Door }

func (noChanges) Look(*storage.Act, number.N) (mergequeue.Report, bool) {
	return mergequeue.Report{}, false
}

func (noChanges) Withdraw(*storage.Act, number.N) (number.N, bool) { return 0, false }

// badRun has the run 41, which is bad, and 43 of another project, which goes on. It cannot stop one.
type badRun struct{ machines.Door }

func (badRun) Status(_ *storage.Act, n number.N) (machines.Report, bool) {
	if n == 43 {
		return machines.Report{Project: "/another/project.git"}, true
	}
	return machines.Report{State: number.State{Is: number.Bad, Why: "exit 1"}}, n == 41
}

// No work stands still unnoticed: a pass that would wait for a bad number says so
// and leaves the item as it is, also when it is to go to the caller himself. The
// same holds for open and wake, and for a number that does not exist. Nor does a
// test of another project end by a slip, every project stop where one was meant, or main
// stay red unnoticed: what looks at it cannot be set to count changes instead. And
// the number of builders, which the user pays for, only he and the manager set.
// Whoever slips in the form of any command reads how that one goes, and not the
// whole list. An empty name, as "$WHO" that is not set, does not end an item or an
// automation. Whoever opened an item reads what came of it, done or dropped: a script
// that fails before "| core pass N done" does not end it.
func TestASlipIsRefusedAndNothingIsDone(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		p := commands.Parts{Agents: anyAgent{project: "/some/project.git", heard: filepath.Join(home, "heard")}, Queue: noChanges{}, Machines: badRun{},
			Housekeeping: noPause{}, Documents: documents.New(noFolder),
			Projects: notedProjects{updated: filepath.Join(home, "updated")}}
		p.Tracker = tracker.New(nil, p.Agents, p.Documents,
			func(a *storage.Act, n number.N) (number.State, bool) {
				if item, ok := p.Tracker.Look(a, n); ok {
					return item.State, true
				}
				run, ok := p.Machines.Status(a, n)
				return run.State, ok
			}, nil)
		return p
	})
	p.start(t)
	t.Setenv("CORE_AGENT", "planner-1")
	if a := receive(t, p.call("the order", "open", "builder-1")); a != (answer{"1\n", 0}) {
		t.Fatalf("open gave %+v", a)
	}
	t.Setenv("CORE_AGENT", "builder-1")
	before := receive(t, p.call("", "read", "1"))
	for _, to := range []string{"done", "reviewer-1", "builder-1"} {
		if a := receive(t, p.call("report", "pass", "1", to, "after", "41")); a != (answer{"Nothing was passed: 41 is bad (exit 1)\n", 1}) {
			t.Errorf("the pass to %s gave %+v", to, a)
		}
		if after := receive(t, p.call("", "read", "1")); after != before {
			t.Errorf("the pass to %s changed %+v to %+v", to, before, after)
		}
	}
	if a := receive(t, p.call(" \n", "pass", "1", "done")); a != (answer{"The text on stdin is empty. Nothing was done.\n", 1}) {
		t.Errorf("done without a text gave %+v", a)
	}
	if after := receive(t, p.call("", "read", "1")); after != before {
		t.Errorf("done without a text changed %+v to %+v", before, after)
	}
	list := receive(t, p.call("", "list"))
	names := map[string]bool{}
	for _, line := range strings.Split(receive(t, p.call("", "--help")).text, "\n") {
		if words := strings.Fields(line); len(words) > 1 && words[0] == "core" {
			names[words[1]] = true
		}
	}
	if len(names) < 15 {
		t.Errorf("the whole list has only %v", names)
	}
	for name := range names {
		how := receive(t, p.call("", name, "--help"))
		if how.exit != 1 || len(how.text) > 1000 || !strings.HasPrefix(how.text, "Nothing was done. This is how it goes:\ncore "+name) {
			t.Errorf("%s --help gave %+v", name, how)
		}
		slip := []string{name, "version", "x", "y"}
		switch name {
		case "find": // it takes any words
			slip = slip[:1]
		case "read", "write": // stdout is for the text, and this goes to stderr
			how.text = ""
		}
		a := receive(t, p.call("a text", slip...))
		first, lines, _ := strings.Cut(a.text, "\n") // the first one can name the word
		if _, want, _ := strings.Cut(how.text, "\n"); a.exit != 1 || lines != want || how.text != "" && !strings.HasPrefix(first, "Nothing was done") {
			t.Errorf("%q gave %+v, not %+v", slip, a, how)
		}
	}
	if a := receive(t, p.call("an order", "open", "bilder")); a != (answer{"Nobody is called bilder here. Nothing was done.\n", 1}) {
		t.Errorf("an order for nobody gave %+v", a)
	}
	for _, words := range [][]string{{"open", ""}, {"pass", "1", ""}, {"hand-in", ""}, {"hand-in", "1", ""},
		{"whenever", "main is red", "to", ""}, {"whenever", "looks", "5", "changes", "to", ""}} {
		_, how, _ := strings.Cut(receive(t, p.call("", words[0], "--help")).text, "\n")
		if a := receive(t, p.call("a text", words...)); a != (answer{"Nothing was done: WHO is empty. This is how it goes:\n" + how, 1}) {
			t.Errorf("%q gave %+v", words, a)
		}
		if after := receive(t, p.call("", "read", "1")); after != before {
			t.Errorf("%q changed %+v to %+v", words, before, after)
		}
	}
	heard := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.home, "heard"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	old := heard()
	for _, start := range [][]string{{"open"}, {"pass", "1"}} {
		for _, to := range [][]string{{"builder", "low"}, {"builder", ""}, {"builder", "high", "medium"},
			{"builder", "after", "1", "high"}, {"medium", "builder"}, {"builder-1", "high"}, {"tester", "xhigh"}} {
			words := append(start, to...)
			if a := receive(t, p.call("a slip", words...)); a.exit != 1 || !strings.Contains(a.text, "core "+start[0]) {
				t.Errorf("%q gave %+v", words, a)
			}
		}
	}
	if after := receive(t, p.call("", "read", "1")); after != before || heard() != old {
		t.Errorf("a refused assignment left %+v and %q", after, heard())
	}
	for n, why := range map[string]string{"41": "41 is bad (exit 1)", "42": "there is no 42"} {
		for did, words := range map[string][]string{"opened": {"open", "builder-1"}, "passed": {"pass", "1", "done"}, "done": {"wake"}} {
			if a := receive(t, p.call("a text", append(words, "after", n)...)); a != (answer{"Nothing was " + did + ": " + why + "\n", 1}) {
				t.Errorf("%s after %s gave %+v", words[0], n, a)
			}
		}
	}
	for _, words := range [][]string{{"pause"}, {"pause", "shop"}, {"resume"}} { // noPause cannot do either
		if a := receive(t, p.call("a reason", words...)); a.exit != 1 || !strings.Contains(a.text, "\ncore "+words[0]+" all|here") {
			t.Errorf("%q, which does not say what is meant, gave %+v", words, a)
		}
	}
	if after := receive(t, p.call("", "list")); after != list {
		t.Errorf("the refusals changed the list %+v to %+v", list, after)
	}
	t.Setenv("CORE_AGENT", "builder-2")
	if a := receive(t, p.call("report", "pass", "1", "done")); a != (answer{"Nothing was passed: 1 is with builder-1\n", 1}) {
		t.Errorf("the pass by somebody else gave %+v", a)
	}
	if a := receive(t, p.call("new text", "change", "1")); a != (answer{"Nothing was changed: 1 is with builder-1\n", 1}) {
		t.Errorf("the change by somebody else gave %+v", a)
	}
	if a := receive(t, p.call("", "run", "stop", "43")); a != (answer{"Nothing was stopped: 43 is of the project /another/project.git\n", 1}) {
		t.Errorf("the stop of a run of another project gave %+v", a)
	}
	// Whoever is only woken still owes his item: the answer has the command that lets it wait.
	t.Setenv("CORE_AGENT", "person")
	second := strings.TrimSpace(receive(t, p.call("another order", "open", "builder-2")).text)
	t.Setenv("CORE_AGENT", "builder-1")
	woken := receive(t, p.call("a text", "wake", "after", second, "2099-12-27", "09:40"))
	_, command, _ := strings.Cut(woken.text, "say so with: core ")
	if a := receive(t, p.call("", strings.Fields(command)...)); a != (answer{"1: builder-1 after " + second + ", 27 Dec 2099 09:40\n", 0}) {
		t.Errorf("wake gave %+v, and its command %+v", woken, a)
	}
	_, howBuilders, _ := strings.Cut(receive(t, p.call("", "builders", "--help")).text, "\n")
	for _, try := range []struct {
		who, n   string
		want     answer
		builders int
	}{
		{"manager-1", "2", answer{"Builders at once from now on: 2.\n", 0}, 2},
		{"builder-1", "3", answer{"Only the user and the manager set the number of builders. Tell the manager. Nothing was done.\n", 1}, 2},
		{"manager-1", "three", answer{"Nothing was done: three is no number. This is how it goes:\n" + howBuilders, 1}, 2},
		{"manager-1", "-1", answer{"A project has from 0 to 1000 builders at once, not -1. Nothing was done.\n", 1}, 2},
		{"manager-1", "0", answer{"Builders at once from now on: 0. None begins, not even to repair main. Whoever is at work goes on.\n", 0}, 0},
	} {
		t.Setenv("CORE_AGENT", try.who)
		if a := receive(t, p.call("", "builders", try.n)); a != try.want {
			t.Errorf("core builders %s by %s gave %+v", try.n, try.who, a)
		}
		// A refresh for two must not stand in for the one for zero.
		err := os.Remove(filepath.Join(p.home, "updated"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if updated := err == nil; updated != (try.want.exit == 0) {
			t.Errorf("core builders %s by %s called UpdateFile: %t", try.n, try.who, updated)
		}
		if a := receive(t, p.call("", "projects")); a != (answer{fmt.Sprintf("/some/project.git: /some/folder (is not there now), builders: %d\n", try.builders), 0}) {
			t.Errorf("after core builders %s by %s, core projects gave %+v", try.n, try.who, a)
		}
	}
	t.Setenv("CORE_AGENT", "builder-2")
	if a := receive(t, p.call("a slip\n", "pass", second, "dropped")); a.exit != 0 {
		t.Errorf("the drop gave %+v", a)
	}
	if got := heard(); !strings.Contains(got, "dropped by builder-2: “a slip”.") {
		t.Errorf("after the drop %q", got)
	}
	t.Setenv("CORE_AGENT", "builder-1")
	if a := receive(t, p.call("the report", "pass", "1", "done")); a != (answer{"1: done\n", 0}) {
		t.Errorf("done with a text gave %+v", a)
	}
	automations := receive(t, p.call("", "whenever"))
	if a := receive(t, p.call("a text", "whenever", "main is red", "1", "changes", "to", "tester")); a.exit != 1 {
		t.Errorf("counting changes for main is red gave %+v", a)
	}
	if after := receive(t, p.call("", "whenever")); after != automations || !strings.Contains(after.text, "main is red: each time main is red, to test-architect. Sent only then:\n\n") {
		t.Errorf("the refusal changed what runs by itself from %+v to %+v", automations, after)
	}

	// Both commands must agree with the heading that reaches the builder.
	t.Setenv("CORE_AGENT", "manager-1")
	if a := receive(t, p.call("", "builders", "1")); a.exit != 0 {
		t.Fatal(a)
	}
	assign := func(command, effort string) string {
		t.Helper()
		previous := heard()
		a := receive(t, p.call("the job", strings.Fields(command)...))
		if a.exit != 0 {
			t.Fatalf("%s: %+v", command, a)
		}
		item, _, _ := strings.Cut(strings.TrimSpace(a.text), ":")
		for what, got := range map[string]string{
			"list":     receive(t, p.call("", "list")).text,
			"read":     receive(t, p.call("", "read", item)).text,
			"delivery": strings.TrimPrefix(heard(), previous),
		} {
			heading, _, _ := strings.Cut(got, "\n\n")
			if strings.Count(heading, "builder: ") != 1 || !strings.Contains(heading, "builder: "+effort) {
				t.Errorf("%s: %s gave %q", command, what, got)
			}
		}
		return item
	}
	for _, pair := range []struct{ open, first, pass, next string }{
		{"builder medium after 1", "medium", "builder xhigh", "xhigh"},
		{"builder xhigh", "xhigh", "builder after 1", "high"},
		{"builder", "high", "builder medium after 1", "medium"},
		{"builder high", "high", "builder-1 after 1", "medium"},
		{"builder-1", "medium", "builder high", "high"},
	} {
		item := assign("open "+pair.open, pair.first)
		assign("pass "+item+" "+pair.pass, pair.next)
		if a := receive(t, p.call("done", "pass", item, "done")); a.exit != 0 {
			t.Fatal(a)
		}
	}
}
