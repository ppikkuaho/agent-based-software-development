package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
)

// Freehand also reports what it does between the session and its result, with
// fields of its own. A failed request that it repeats successfully must not
// turn a finished turn into a lost one.
func TestOtherEventsDoNotSpoilTheResult(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "sessions", "one")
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
