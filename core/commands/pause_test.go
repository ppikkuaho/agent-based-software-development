package commands_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"core/commands"
)

// Nobody but the user undoes a pause or a share of this Mac that they have set, or gives
// out a word as theirs; what an agent has set, or the user has ended, everybody can still
// change. Whoever is refused leaves the records as they were. Only the user would notice if this broke.
func TestOnlyTheUserUndoesWhatTheyHaveSet(t *testing.T) {
	p := newProgram(t, func(string) commands.Parts {
		return commands.Parts{Agents: anyAgent{project: "/some/project.git"}, Tracker: nothingOpen{}}
	})
	p.start(t)
	do := func(who, text string, words ...string) answer {
		t.Helper()
		t.Setenv("CORE_AGENT", who)
		return receive(t, p.call(text, words...))
	}
	do("person", "", "use") // the records are there once it answers
	db, err := sql.Open("sqlite3", filepath.Join(p.home, "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	change := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	recorded := func(kinds string) (all string) {
		t.Helper()
		query := "select coalesce(group_concat(kind || key || value, char(10)), '') from (select * from record where part in ('housekeeping', 'machines') and kind like ? order by id)"
		if err := db.QueryRow(query, kinds).Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	since := func() string { _, after, _ := strings.Cut(recorded("pause"), `"Since":`); return after }
	set := func(who string) {
		t.Helper()
		change("delete from record where part in ('housekeeping', 'machines')")
		if who != "" {
			for _, words := range [][]string{{"pause", "all"}, {"pause", "here"}, {"leave-free", "50"}} {
				if a := do(who, "the first reason", words...); a.exit != 0 {
					t.Fatalf("%q by %s gave %+v", words, who, a)
				}
			}
		}
	}

	shown := map[string]string{"all": ", all projects: ", "here": ", /some/project.git: ", "25": "25 percent of this Mac stay free"}
	for _, owner := range []string{"", "builder-2", "person"} {
		for _, words := range [][]string{{"pause", "all"}, {"pause", "here"}, {"resume", "all"}, {"resume", "here"}, {"leave-free", "25"}} {
			for _, caller := range []struct{ name, word string }{{"person", ""}, {"manager-1", "person"}, {"manager-1", ""}, {"builder-1", ""}, {"builder-1", "person"}} {
				set(owner)
				before, began := recorded("%"), since()
				said := words
				if caller.word != "" {
					said = append(said[:2:2], caller.word)
				}
				got := do(caller.name, "their second word", said...)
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
					if after := recorded("%"); after != before {
						t.Errorf("%s, and changed\n%s\nto\n%s", what, before, after)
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
				if words[0] == "pause" && words[1] == "all" && owner != "" && since() != began {
					t.Errorf("%s, and the pause has another beginning", what)
				}
				if words[0] == "resume" && caller.word != "" && owner != "" && !strings.Contains(recorded("%"), "their second word") {
					t.Errorf("%s, and the user's words are not kept", what)
				}
			}
		}
	}

	// Each share of the user's binds the others, whatever number they want, until the user ends it with 0.
	for _, share := range []string{"75", "50", "25"} {
		for _, ends := range [][]string{{"person", "leave-free", "0"}, {"manager-1", "leave-free", "0", "person"}} {
			set("")
			do("person", "", "leave-free", share)
			for _, who := range []string{"builder-1", "manager-1"} {
				for _, wanted := range []string{"75", "50", "25", "0"} {
					before := recorded("%")
					if a := do(who, "", "leave-free", wanted); a.exit == 0 || recorded("%") != before {
						t.Errorf("leave-free %s by %s, over %s of the user's, gave %+v", wanted, who, share, a)
					}
				}
			}
			do(ends[0], "", ends[1:]...)
			if use := do("builder-1", "", "use").text; !strings.Contains(use, "\n0 percent of this Mac stay free, set by the user on ") {
				t.Errorf("after %q core use shows %s", ends, use)
			}
			for _, who := range []string{"manager-1", "builder-1"} { // the second finds no mark of the user's from the first
				a := do(who, "", "leave-free", share)
				if use := do("builder-1", "", "use").text; a.exit != 0 || !strings.Contains(use, "\n"+share+" percent of this Mac stay free, set by "+who+" on ") {
					t.Errorf("leave-free %s by %s, after %q, gave %+v, and core use shows %s", share, who, ends, a, use)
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
	const own, other = "/some/project.git", "/another/project.git"
	ofAll := []string{"Still on: Paused since ", ", all projects: builder-2: a reason\nIt ends with core resume all\n"}
	ofOne := func(project string) string {
		return ", " + project + ": builder-2: a reason\nIt ends with core resume here, in the folder of that project\n"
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
		{"here other", "all", []string{"The pause of all projects has ended.\n", ofOne(own), ofOne(other)}},
		{"", "here", []string{"The pause of " + own + " has ended.\n"}},
	} {
		for _, where := range strings.Fields(step.pause) {
			if where == "other" { // the record of the first with another name: every agent here is of the first project
				change("insert into record (part, kind, key, value) select part, kind, ?1, replace(value, ?2, ?1) from record where part = 'housekeeping' and kind = 'pause of one' and key = ?2", other, own)
				continue
			}
			do("builder-2", "a reason", "pause", where)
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

	// A version from before this rule has set both anew: nobody could change them if they were still the user's.
	set("person")
	change(`update record set value = '{"On":true,"Why":"older","Since":"2026-12-26T15:00:00Z"}' where part = 'housekeeping' and kind = 'pause'`)
	change("update record set value = '75' where part = 'machines' and kind = 'leave free'")
	if use := do("builder-1", "", "use").text; !strings.Contains(use, "older") || !strings.Contains(use, "75 percent of this Mac stay free\n") {
		t.Errorf("after the older version core use shows %s", use)
	}
	for _, words := range [][]string{{"resume", "all"}, {"leave-free", "0"}} {
		if a := do("builder-1", "", words...); a.exit != 0 {
			t.Errorf("%q after the older version gave %+v", words, a)
		}
	}
}
