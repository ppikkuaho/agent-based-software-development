package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
)

// saved is a home with the conversation "one", and the folder of that.
func saved(t *testing.T) (home, dir string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(home, "sessions", "one")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"session.json": `{"id":"one","cwd":"/work","interactive":false}`,
		"config.json":  `{"model":"m","workdir":"/work","reasoning_effort":"high"}`,
	} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return home, dir
}

// Freehand also reports what it does between the session and its result, with
// fields of its own. A failed request that it repeats successfully must not
// turn a finished turn into a lost one.
func TestOtherEventsDoNotSpoilTheResult(t *testing.T) {
	home, dir := saved(t)
	h := Headless{Home: home, Directory: "/work", Model: "m", Effort: "high"}
	stream := `{"type":"session","id":"one","path":"` + dir + `","resumed":false}
{"type":"retry","reason":"HTTP 500","status":500,"wait_s":1.0,"summary":["busy"]}
{"type":"result","session":"` + dir + `","model":"m","status":"done","summary":"finished"}
`
	out, err := h.observe(json.NewDecoder(strings.NewReader(stream)), func(project.Session) error { return nil })
	if err != nil || out.Status != "done" || out.Summary != "finished" {
		t.Fatal(out, err)
	}
}

// Freehand refuses a turn of an earlier conversation, as when its login does not
// work, with a result that names no model. Its sentence has to arrive, and no
// other result that does not fit may be taken for one of this turn.
func TestRefusedTurnSaysWhy(t *testing.T) {
	home, dir := saved(t)
	h := Headless{Home: home, Directory: "/work", Model: "m", Effort: "high", Resume: &project.Session{Home: home, ID: "one"}}
	const why = `Claude needs "claude": {"program": "/absolute/path"} in config.json; found '/gone/claude'.`
	for name, c := range map[string]struct {
		status, session, model string
		taken                  bool
	}{
		"as Freehand prints it": {"error", dir, "", true},
		"another conversation":  {"error", dir + "2", "", false},
		"another model":         {"error", dir, `, "model": "other"`, false},
		"another status":        {"done", dir, "", false},
	} {
		stream := `{"type": "session", "id": "one", "path": "` + dir + `", "resumed": true}
{"type": "result", "status": "` + c.status + `", "summary": "Claude needs \"claude\": {\"program\": \"/absolute/path\"} in config.json; found '/gone/claude'.", "session": "` + c.session + `"` + c.model + `}
`
		out, err := h.observe(json.NewDecoder(strings.NewReader(stream)), func(project.Session) error { return nil })
		if c.taken && (err != nil || out.Status != "error" || out.Summary != why) {
			t.Error(name, out, err)
		}
		if !c.taken && (err == nil || err.Error() != "headless result mismatch" || out.Status != "") {
			t.Error(name, out, err)
		}
	}
}

// The settings can go elsewhere in more than one way, and the manager does not
// start as the other roles do. Both would be seen only on a bill.
func TestOnlyClaudeIsTheActiveConnection(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gui2-freehand"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	for text, claude := range map[string]bool{
		`{"provider":"claude"}`:                                           true,
		`{"provider":"claude","gateway":null}`:                            true,
		`{"provider":"anthropic"}`:                                        false,
		`{"model":"claude-opus-5-6"}`:                                     false, // Freehand then takes OpenAI.
		`{"provider":"claude","gateway":{"api_base":"http://127.0.0.1"}}`: false,
		`{`: false,
		"":  false, // There is no file.
	} {
		file := filepath.Join(home, "config.json")
		err := os.Remove(file)
		if text != "" {
			err = os.WriteFile(file, []byte(text), 0600)
		}
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		args, err := start(nil, Role{Model: "m", Effort: "e"}, home, home, bin)
		if claude != (err == nil) || claude != (args != nil) || err != nil && !strings.Contains(err.Error(), "active connection") {
			t.Error(text, err)
		}
	}
}
