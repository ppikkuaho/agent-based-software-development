//go:build go1.25

package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

// freehand is a stand-in that resumes the conversation in the folder $d and then
// runs the script. The gui2 beside it does nothing.
func freehand(t *testing.T, script string) {
	t.Helper()
	own, err := sessions.OwnFolder()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"gui2": "", "gui2-freehand": `d=$FREEHAND_HOME/sessions/$9
echo '{"type":"session","id":"'"$9"'","resumed":true,"path":"'"$d"'"}'
` + script} {
		file := filepath.Join(own, name)
		t.Cleanup(func() { os.Remove(file) })
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"+text), 0700); err != nil {
			t.Fatal(err)
		}
	}
}

// conversation is one that has ended its turn and can have another in root.
func conversation(t *testing.T, dir, root, id, role, lock string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	session := filepath.Join(root, "sessions", id)
	must(os.MkdirAll(filepath.Join(session, ".state"), 0700))
	must(os.Mkdir(filepath.Join(session, "log"), 0700))
	for name, text := range map[string]string{
		".state/session.lock": "",
		".state/meta.json":    `{"status":"idle"}`,
		"session.json":        `{"id":"` + id + `","cwd":"` + root + `","interactive":false}`,
		"config.json":         `{"model":"m","reasoning_effort":"e","workdir":"` + root + `"}`,
		"transcript.json":     `{"items":[{}]}`,
		"log/journal.jsonl":   "",
	} {
		must(os.WriteFile(filepath.Join(session, name), []byte(text), 0600))
	}
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	h := sessions.Headless{Home: root, Directory: root, Model: "m", Effort: "e"}
	must(remember(dir, lock, role, false, h, project.Session{Home: root, ID: id}))
}

// A later turn is a process of its own and has to find its role's settings and
// instruction again. If it does not, nothing fails: every turn just costs more,
// and after a compaction the agent no longer knows what it was told to do. With
// a TZ it would read and write the wrong time wherever that is not the zone.
// Without PYTHONDONTWRITEBYTECODE Python leaves a cache, and the worktree is never
// removed. Without the last one a compaction replaces the order by a summary.
func TestLaterTurnHasWhatItsRoleHasNow(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, _ := working(t, root) // It has a planner and a worker, among others.
	dir, err := p.Operations()
	must(err)
	must(Settings{Home: root}.Record(p))
	freehand(t, `echo "$CLAUDE_CODE_PROMPT_CACHE_TTL|$GUI2_COMPACT_AT|$GUI2_INSTRUCTION|${TZ-the zone of the Mac}|$PYTHONDONTWRITEBYTECODE|$GUI2_FIRST_STAYS" > "$d/given"
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`)
	must(os.Mkdir(filepath.Join(root, ".git"), 0700)) // The worktree is there.
	stays := ""                                       // 1 for a role whose first message stays as it is
	turn := func(id, life, compactAt, instruction string) {
		t.Helper()
		to := project.Session{Home: root, ID: id}
		m, err := s.Send(p.Manager, id, 0, "news")
		must(err)
		// This stand-in for Freehand leaves its message to the test.
		if err = receive(p, s, to); err == nil || !strings.Contains(err.Error(), "without taking message") {
			t.Fatal(id, err)
		}
		must(s.Accept(to, []int64{m.ID}))
		given, err := os.ReadFile(filepath.Join(root, "sessions", id, "given"))
		must(err)
		if got, want := strings.TrimSpace(string(given)), life+"|"+compactAt+"|"+instruction+"|the zone of the Mac|1|"+stays; got != want {
			t.Fatalf("%s has %q, want %q", id, got, want)
		}
	}
	// The model and the effort are not those of the settings: a conversation
	// keeps its own, or the turn is refused.
	for id, role := range map[string]string{"planner": "", "designer": "designer", "worker": ""} {
		conversation(t, dir, root, id, role, filepath.Join(dir, id+".lock"))
	}
	designer := guidance["designer"] + " " + messaging
	turn("planner", "1h", "", guidance["planner"]+" "+messaging) // from before roles were noted, and known by name
	turn("worker", "", "", messaging)                            // the same, and not known by name
	stays = "1"
	turn("designer", "5m", "", designer)
	worker := project.Session{Home: root, ID: "worker"}
	must(remember(dir, filepath.Join(dir, "worker.lock"), "implementer", false, sessions.Headless{Home: root, Directory: root, Model: "m", Effort: "e"}, worker))
	turn("worker", "1h", "", Settings{}.Implementer().Instruction)
	name, err := settingsPath(p)
	must(err)
	data, err := os.ReadFile(name)
	must(err)
	must(os.WriteFile(name, []byte(strings.ReplaceAll(string(data), `"5m"`, `"1h", "CompactAt": 400000`)), 0600))
	turn("designer", "1h", "400000", designer)

	// Who runs the code is told how while a model in the sandbox can have written it, and only then.
	as := func(role string) {
		t.Helper()
		must(remember(dir, filepath.Join(dir, "designer.lock"), role, false, sessions.Headless{Home: root, Directory: root, Model: "m", Effort: "e"}, project.Session{Home: root, ID: "designer"}))
	}
	reviewers := func(closed string) {
		t.Helper()
		for _, role := range []string{"code", "qa"} {
			as(role)
			turn("designer", "1h", "400000", guidance[role]+" "+closed+messaging)
		}
	}
	reviewers("")
	data, err = os.ReadFile(name)
	must(err)
	must(os.WriteFile(name, []byte(strings.Replace(string(data), "{", `{"Models": [{"Model": "small", "Sandbox": true}],`, 1)), 0600))
	reviewers("Run the code with dev run where that is enough. What such a model wrote then runs in a sandbox and not with the rights of the user. ")
	as("designer")
	turn("designer", "1h", "400000", designer)
	as("delegate")
	turn("designer", "1h", "400000", messaging)
	stays = "" // These have a charter or an assignment from days ago in front, and need today's instruction.
	for _, role := range []string{"architect", "coordinator", "planner", "test-engineer"} {
		as(role)
		turn("designer", "1h", "", guidance[role]+" "+messaging)
	}
}

// The files of conversations from earlier builds have the program and the
// environment of a turn. A turn from such a file has to be of this build all the
// same, and a new file has neither. The other tests have no file with them.
func TestTurnIsNotOfTheBuildInItsFile(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, old := range map[string]string{
		"new":     "{",
		"earlier": `{"Binary": "/earlier/gui2-freehand", "Env": ["GUI2_GO_SDK=/earlier/go", "GUI2_GO_MODULES=/earlier/modules"],`,
	} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			p, s, a := working(t, root)
			dir, err := p.Operations()
			must(err)
			must(Settings{Home: root, SDK: "/go", Modules: "/modules"}.Record(p))
			freehand(t, `env > "$d/given"
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`)
			must(os.Mkdir(filepath.Join(root, ".git"), 0700))
			worker := a.Target.Session
			conversation(t, dir, root, worker.ID, "implementer", lockPath(dir, root))
			h := sessions.Headless{Binary: "/a/program", Home: root, Directory: root, Model: "m", Effort: "e", Env: []string{"A=b"}}
			must(remember(dir, lockPath(dir, root), "implementer", false, h, worker))
			file := recallPath(dir, worker.ID)
			data, err := os.ReadFile(file)
			must(err)
			if strings.Contains(string(data), `"Binary"`) || strings.Contains(string(data), `"Env"`) {
				t.Fatalf("the file has the program or the environment: %s", data)
			}
			must(os.WriteFile(file, []byte(strings.Replace(string(data), "{", old, 1)), 0600))
			_, err = s.Send(p.Manager, worker.ID, 0, "news")
			must(err)
			// This stand-in for Freehand does not take its message.
			if err = receive(p, s, worker); err == nil || !strings.Contains(err.Error(), "without taking message") {
				t.Fatal(err)
			}
			given, err := os.ReadFile(filepath.Join(root, "sessions", worker.ID, "given"))
			must(err)
			if !strings.Contains(string(given), "GUI2_PROJECT="+p.Workspace) || strings.Contains(string(given), "GUI2_GO_") {
				t.Fatalf("the turn has the environment %s", given)
			}
		})
	}
}

// The coordinator can take a ticket from an agent that it hears is out of reach.
// While its model answers nobody it must not hear that, and otherwise it has to,
// once, with the reason: nobody else sees it. No other test has a turn that
// fails; trials/limit.py has no failure of one agent alone.
func TestOnlyAnAgentOutOfReachIsReported(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const ran = `,"model":"m"}'; exit 1`
	for _, c := range []struct {
		status, words, problem string
		reports                int
		end                    string // the rest of the result, and the exit
	}{
		{"stopped_usage_limit", "Usage limit reached", sessions.Unanswered + ": Usage limit reached", 0, ran},
		{"stopped_unanswered", "No answer", sessions.Unanswered + ": No answer", 0, ran},
		{"error", "Prompt is too long", "Prompt is too long", 1, ran},
		// Freehand refuses the turn before it asks the model, and names none.
		{"error", "The login m has no saved key.", "The login m has no saved key.", 1, `}'; exit 2`},
	} {
		t.Run(c.words, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			p, s, a := working(t, root)
			dir, err := p.Operations()
			must(err)
			must(Settings{Home: root}.Record(p))
			freehand(t, `echo '{"type":"result","session":"'"$d"'","status":"`+c.status+`","summary":"`+c.words+`"`+c.end)
			must(os.Mkdir(filepath.Join(root, ".git"), 0700))
			must(os.WriteFile(lockPath(dir, root), nil, 0600))
			worker := a.Target.Session
			conversation(t, dir, root, worker.ID, "implementer", lockPath(dir, root))
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
			must(w.attendTicket(a))
			for range 2 {
				if Receive(p, worker.ID) == nil {
					t.Fatal("the turn did not fail")
				}
				must(w.attendTicket(a))
			}
			held, err := s.Pending(worker)
			must(err)
			if len(held) != 1 || held[0].Text != reminder(a.Attempt) || held[0].Problem != c.problem {
				t.Fatalf("held %+v, want the reminder with %q", held, c.problem)
			}
			up, err := s.Pending(p.Manager) // There is no coordinator.
			must(err)
			if len(up) != c.reports || c.reports == 1 && !strings.Contains(up[0].Text, unreachable("ticket T (attempt 1)", c.problem)) {
				t.Fatalf("the coordinator heard %+v, want %d", up, c.reports)
			}
		})
	}
}
