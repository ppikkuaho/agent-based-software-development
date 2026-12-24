package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// An agent hands in with the command it is told, so a wrong one, or a path that
// is not the project's, leaves the work undone. No other test reads what a role
// is told at its start or in its reminder.
func TestAssignmentsSayHowTheyEnd(t *testing.T) {
	for _, c := range []struct {
		owed       work.Owed
		start, end string
	}{
		{work.Owed{Kind: work.Architecture, Subject: "a", Decision: "d"}, work.Architecture, "It ends with gui2 architecture offer /p."},
		{work.Owed{Kind: work.Design, Subject: "a", Decision: "d"}, work.Design, "It ends with gui2 design offer /p."},
		{work.Owed{Kind: work.Planning, Subject: "a", Decision: "d"}, work.Planning, "It ends with gui2 plan record /p."},
		{work.Owed{Kind: work.Planning, Subject: "a", Decision: "d", Reason: "r"}, work.Planning, "It ends with gui2 plan record /p."},
		{work.Owed{Kind: work.Review, Subject: "a"}, work.FunctionalQA, "It ends with gui2 review record /p."},
		{work.Owed{Kind: work.Review, Subject: "a"}, work.CodeReview, "It ends with gui2 review record /p."},
		{work.Owed{Kind: work.Review, Subject: "a", Decision: "d"}, "", "It ends with gui2 review recheck /p."},
	} {
		if c.start != "" && ending(work.Owed{Kind: c.start}, "/p") != c.end {
			t.Error("start of", c.start, ending(work.Owed{Kind: c.start}, "/p"))
		}
		if text := roleReminder(c.owed, "/p"); !strings.Contains(text, ". "+c.end+" If you need") {
			t.Error("reminder", text)
		}
		if text := assigned(c.owed, "/p"); c.owed.Kind != work.Review && !strings.HasSuffix(text, ". "+c.end) {
			t.Error("message", text)
		}
	}
}

// The same function starts roles whose work no command ends. One that is told
// of a command would look for it, or use it.
func TestOnlyDutiesWithACommandSayHowTheyEnd(t *testing.T) {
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
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	r := Runner{Project: p, Bin: root, Settings: Settings{Home: root}} // It has no Freehand, so nothing starts.
	architect := project.Session{Home: root, ID: "architect"}
	due, err := s.FirstStarts()
	must(err)
	// With a model of another maker a role would send it the records of the project.
	dir, err := p.Operations()
	must(err)
	settings := filepath.Join(dir, "settings.json")
	must(os.WriteFile(settings, []byte(`{"Models":[{"Model":"`+model+`","Maker":"other","Later":1}]}`), 0600))
	for _, f := range due {
		if _, err := r.firstTurn(f); err == nil || !strings.Contains(err.Error(), "which Models gives to the maker other") {
			t.Fatal(f.Kind, err)
		}
	}
	must(os.Remove(settings))
	for _, f := range due {
		if out, err := r.firstTurn(f); err == nil || out.ProcessStarted {
			t.Fatal(f.Kind, "started", err)
		}
	}
	launch, err := s.ReserveInitial(entry.ArchitectureJob, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, architect))
	pair, err := s.PrepareProposals(architect, entry.ArchitectureJob, "key", work.ProposalInputs{Brief: "b", Inputs: "i"})
	must(err)
	if err = r.Delegate(architect, pair); err == nil {
		t.Fatal("a proposal started")
	}
	inputs, err := filepath.Glob(filepath.Join(dir, "execution-*", "order.txt"))
	must(err)
	found := map[string]int{}
	for _, name := range inputs {
		data, err := os.ReadFile(name)
		must(err)
		between, input, _ := strings.Cut(strings.Replace(string(data), messaging+"\n\n", "", 1), "{")
		switch {
		case strings.Contains(input, `"CoordinatorAssignment"`):
			found["coordinator "+between]++
		case strings.Contains(input, `"Destination"`):
			found["proposal "+between]++
		default:
			found["architect "+between]++
		}
	}
	want := "architect " + guidance["architect"] + " It ends with gui2 architecture offer " + p.Workspace + ".\n\n"
	if len(inputs) != 4 || found["coordinator "+guidance["coordinator"]+" "] != 1 || found["proposal "] != 2 || found[want] != 1 {
		t.Fatalf("%q", found)
	}
}
