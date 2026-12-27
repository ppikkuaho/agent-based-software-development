package commands_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"core/commands"
	"core/housekeeping"
	"core/machines"
	"core/storage"
)

type heardResume struct {
	housekeeping.Door
	said string
}

func (h *heardResume) Resume(a *storage.Act, project, said string) {
	h.said = said
	h.Door.Resume(a, project, said)
}

// Nobody but the user undoes a pause or a share of this Mac that they have set, or gives
// out a word as theirs; what an agent has set, everybody can still change. Whoever is
// refused leaves both settings as they were. Only the user would notice if this broke.
func TestOnlyTheUserUndoesWhatTheyHaveSet(t *testing.T) {
	const own, other = "/some/project.git", "/another/project.git"
	// Serve here so the test can ask the same doors as the commands, in the same Store.
	p := emptyProgram(t)
	store, err := storage.Open(p.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	h := &heardResume{Door: housekeeping.New(store, nil)}
	m := machines.New(store, machines.Projects{}, nil)
	parts := commands.Parts{Store: store, Agents: anyAgent{project: own}, Housekeeping: h, Machines: m}
	ended := make(chan error, 1)
	go func() { ended <- commands.Serve(t.Context(), filepath.Join(p.home, "core.sock"), parts) }()
	t.Cleanup(func() {
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	do := func(who, text string, words ...string) answer {
		t.Helper()
		t.Setenv("CORE_AGENT", who)
		return receive(t, p.call(text, words...))
	}
	type settings struct {
		All, Here housekeeping.Pause
		Free      machines.Free
		Said      string
	}
	look := func() (is settings) {
		store.Act(func(a *storage.Act) error {
			is.All, _ = h.PauseOf(a, "")
			is.Here, _ = h.PauseOf(a, own)
			is.Free, is.Said = m.Free(a), h.said
			return nil
		})
		return is
	}
	set := func(who string) {
		t.Helper()
		store.Act(func(a *storage.Act) error {
			h.Resume(a, "", "")
			h.Resume(a, own, "")
			h.Resume(a, other, "")
			m.LeaveFree(a, 0, "", false)
			return nil
		})
		if who != "" {
			for _, words := range [][]string{{"pause", "all"}, {"pause", "here"}, {"leave-free", "50"}} {
				if a := do(who, "the first reason", words...); a.exit != 0 {
					t.Fatalf("%q by %s gave %+v", words, who, a)
				}
			}
		}
	}

	shown := map[string]string{"all": ", all projects: ", "here": ", " + own + ": ", "25": "25 percent of this Mac stay free"}
	for _, owner := range []string{"", "builder-2", "person"} {
		for _, words := range [][]string{{"pause", "all"}, {"pause", "here"}, {"resume", "all"}, {"resume", "here"}, {"leave-free", "25"}} {
			for _, caller := range []struct{ name, word string }{{"person", ""}, {"manager-1", "person"}, {"manager-1", ""}, {"builder-1", ""}, {"builder-1", "person"}} {
				set(owner)
				before := look()
				said := words
				if caller.word != "" {
					said = append(said[:2:2], caller.word)
				}
				const second = "their second word\nexactly so"
				got := do(caller.name, second, said...)
				after := look()
				what := fmt.Sprintf("%q by %s, over what %q has set, gave %+v", said, caller.name, owner, got)

				byUser := caller.name == "person" || caller.name == "manager-1" && caller.word != ""
				slip := caller.name == "builder-1" && caller.word != ""
				kept := owner == "person" && !byUser
				if want := slip || kept && words[0] != "pause"; (got.exit != 0) != want {
					t.Errorf("%s: refused should be %v", what, want)
				}
				hint := "If the user has said so: core " + strings.Join(words, " ") + " person"
				if want := caller.name == "manager-1" && !byUser && (kept || words[0] != "resume"); strings.Contains(got.text, hint) != want {
					t.Errorf("%s: the command with the word person should be named: %v", what, want)
				}
				if slip || kept {
					if after != before {
						t.Errorf("%s, and changed\n%+v\nto\n%+v", what, before, after)
					}
					if reason := "the first reason"; kept && !slip && (!strings.Contains(strings.ToLower(got.text), "the user") || words[0] != "leave-free" && !strings.Contains(got.text, reason)) {
						t.Errorf("%s: it does not say whose this is and why", what)
					}
					continue
				}
				line := ""
				for l := range strings.Lines(do("builder-1", "", "use").text) {
					if strings.Contains(l, shown[words[1]]) {
						line = l
					}
				}
				if (line != "") != (words[0] != "resume") || line != "" && strings.Contains(line, "by the user") != byUser {
					t.Errorf("%s, and core use shows %q", what, line)
				}
				if words[0] == "pause" && owner != "" && (before.All.Since != after.All.Since || before.Here.Since != after.Here.Since) {
					t.Errorf("%s, and the pause has another beginning", what)
				}
				if words[0] == "resume" && caller.word != "" && owner != "" && after.Said != second {
					t.Errorf("%s, but Housekeeping heard %q", what, after.Said)
				}
			}
		}
	}

	// The pause of one project and that of all belong each to who has set it.
	set("")
	do("person", "a reason", "pause", "all")
	do("builder-2", "a reason", "pause", "here")
	if a := do("builder-1", "", "resume", "here"); a.exit != 0 {
		t.Errorf("an agent's pause beside the user's does not end: %+v", a)
	}
	if a := do("builder-1", "", "resume", "all"); a.exit != 1 {
		t.Errorf("the user's pause ends beside an agent's: %+v", a)
	}

	// Whoever ends one pause reads what he has ended, and what still stands still.
	ofAll := []string{"Still on: Paused since ", ", all projects: builder-2: a reason\nIt ends with core resume all\n"}
	ofOne := func(project, by string) string {
		return ", " + project + ": " + by + ": a reason\nIt ends with core resume here, in the folder of that project\n"
	}
	set("")
	for _, step := range []struct {
		pause, resume string
		said          []string
	}{
		{"", "here", []string{own + " had no pause of its own.\n"}},
		{"", "all", []string{"There was no pause of all projects.\n"}},
		{"all", "here", append([]string{own + " had no pause of its own.\n"}, ofAll...)},
		{"here", "here", append([]string{"The pause of " + own + " has ended.\n"}, ofAll...)},
		{"here other", "all", []string{"The pause of all projects has ended.\n", ofOne(own, "builder-2"), ofOne(other, "stranger")}},
		{"", "here", []string{"The pause of " + own + " has ended.\n"}},
	} {
		for _, where := range strings.Fields(step.pause) {
			if where == "other" {
				do("stranger", "a reason", "pause", "here")
			} else {
				do("builder-2", "a reason", "pause", where)
			}
		}
		a := do("builder-1", "", "resume", step.resume)
		still := 0
		for _, part := range step.said {
			if strings.Contains(part, "It ends with") {
				still++
			}
			if !strings.Contains(a.text, part) {
				t.Errorf("resume %s after pause %q does not say %q: %+v", step.resume, step.pause, part, a)
			}
		}
		if a.exit != 0 || strings.Count(a.text, "Still on: ") != still {
			t.Errorf("resume %s after pause %q should name %d pauses that are left: %+v", step.resume, step.pause, still, a)
		}
	}

	// An older version names no owner. An agent can change both settings.
	set("person")
	store.Act(func(a *storage.Act) error {
		h.Resume(a, "", "")
		h.Pause(a, "", "", false, "older")
		m.LeaveFree(a, 75, "", false)
		return nil
	})
	// core/bring-in.sh reads ", built from" on the first line.
	if use := do("builder-1", "", "use").text; !strings.HasPrefix(use, "This is ") || !strings.Contains(use, "older") || !strings.Contains(use, "75 percent of this Mac stay free\n") {
		t.Errorf("after the older version core use shows %s", use)
	}
	for _, words := range [][]string{{"resume", "all"}, {"leave-free", "0"}} {
		if a := do("builder-1", "", words...); a.exit != 0 {
			t.Errorf("%q after the older version gave %+v", words, a)
		}
	}
}
