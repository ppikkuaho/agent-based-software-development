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
	own, err := sessions.OwnFolder()
	must(err)
	for name, script := range map[string]string{"gui2": "", "gui2-freehand": `d=$FREEHAND_HOME/sessions/$9
echo "$CLAUDE_CODE_PROMPT_CACHE_TTL" > "$d/life"
echo '{"type":"session","id":"'"$9"'","resumed":true,"path":"'"$d"'"}'
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`} {
		file := filepath.Join(own, name)
		t.Cleanup(func() { os.Remove(file) })
		must(os.WriteFile(file, []byte("#!/bin/sh\n"+script), 0700))
	}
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
		must(remember(dir, filepath.Join(dir, id+".lock"), role, h, project.Session{Home: root, ID: id}))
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
