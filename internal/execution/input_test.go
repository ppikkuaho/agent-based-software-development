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
	h := sessions.Headless{Home: root, Directory: root, Model: "m", Effort: "e"}
	must(remember(dir, lock, role, h, project.Session{Home: root, ID: id}))
}

// A later turn is a process of its own and has to find its role's cache life
// again. If it does not, nothing fails: every turn just costs more.
func TestLaterTurnHasTheCacheLifeOfItsRole(t *testing.T) {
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
	freehand(t, `echo "$CLAUDE_CODE_PROMPT_CACHE_TTL" > "$d/life"
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`)
	must(os.Mkdir(filepath.Join(root, ".git"), 0700)) // The worktree is there.
	turn := func(id, want string) {
		t.Helper()
		to := project.Session{Home: root, ID: id}
		m, err := s.Send(p.Manager, id, 0, "news")
		must(err)
		// This stand-in for Freehand leaves its message to the test.
		if err = receive(p, s, to); err == nil || !strings.Contains(err.Error(), "without taking message") {
			t.Fatal(id, err)
		}
		must(s.Accept(to, []int64{m.ID}))
		life, err := os.ReadFile(filepath.Join(root, "sessions", id, "life"))
		must(err)
		if got := strings.TrimSpace(string(life)); got != want {
			t.Fatalf("%s has %q, want %q", id, got, want)
		}
	}
	// The model and the effort are not those of the settings: a conversation
	// keeps its own, or the turn is refused.
	for id, role := range map[string]string{"planner": "", "designer": "designer", "worker": ""} {
		conversation(t, dir, root, id, role, filepath.Join(dir, id+".lock"))
	}
	turn("planner", "1h") // from before roles were noted, and known by name
	turn("worker", "")    // the same, and not known by name
	turn("designer", "5m")
	name, err := settingsPath(p)
	must(err)
	data, err := os.ReadFile(name)
	must(err)
	must(os.WriteFile(name, []byte(strings.ReplaceAll(string(data), `"5m"`, `"1h"`)), 0600))
	turn("designer", "1h")
}

// The coordinator can take a ticket from an agent that it hears is out of reach.
// While Claude answers nobody it must not hear that, and otherwise it has to,
// once, with the reason: nobody else sees it. No other test has a turn that
// fails; trials/limit.py has no failure of one agent alone.
func TestOnlyAnAgentOutOfReachIsReported(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		status, words, problem string
		reports                int
	}{
		{"stopped_usage_limit", "Usage limit reached", sessions.Unanswered + ": Usage limit reached", 0},
		{"error", "Claude is not signed in (gone)", sessions.Unanswered + ": Claude is not signed in (gone)", 0},
		{"error", "Prompt is too long", "Prompt is too long", 1},
	} {
		t.Run(c.words, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			p, s, a := working(t, root)
			dir, err := p.Operations()
			must(err)
			must(Settings{Home: root}.Record(p))
			freehand(t, `echo '{"type":"result","session":"'"$d"'","model":"m","status":"`+c.status+`","summary":"`+c.words+`"}'
exit 1
`)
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
