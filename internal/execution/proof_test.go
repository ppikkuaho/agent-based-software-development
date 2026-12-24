package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

// keeper.sh turns a build back by these two files alone. A wrong one takes a
// sound build out of use, or leaves one that cannot start an agent. What a broken
// one said is in the error, and not what start itself adds to the log.
func TestBuildOnTrialNotesItsFirstStart(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const sound = `d=$FREEHAND_HOME/sessions/s; mkdir -p "$d"
echo '{"id":"s","cwd":"'"$PWD"'","interactive":false}' > "$d/session.json"
echo '{"model":"m","reasoning_effort":"e","workdir":"'"$PWD"'"}' > "$d/config.json"
echo '{"type":"session","id":"s","path":"'"$d"'"}'
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'`
	said := strings.Repeat("é", 300)
	broken := "echo first >&2; echo " + said + "é >&2; echo >&2; exit 1"
	for _, c := range []struct {
		name, program, current string
		trying                 bool
		during, after          string // the files while Freehand starts, and at the end
	}{
		{"sound", sound, "new", true, "starting trying ", ""},
		{"broken", broken, "new", true, "starting trying ", "starting trying "},
		{"not in use", sound, "old", true, "trying ", "trying "},
		{"not on trial", sound, "new", false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			app := filepath.Join(root, "app")
			for _, build := range []string{"old", "new"} {
				must(os.MkdirAll(filepath.Join(app, build), 0700))
			}
			must(os.Symlink(c.current, filepath.Join(app, "current")))
			if c.trying {
				must(os.WriteFile(filepath.Join(app, "trying"), []byte("old\n"), 0600))
			}
			look := `for f in starting trying; do test ! -e "` + app + `/$f" || printf '%s ' $f; done`
			program := filepath.Join(app, "new", "gui2-freehand")
			must(os.WriteFile(program, []byte(fmt.Sprintf("#!/bin/sh\n(%s) > '%s/during'\n%s\n", look, root, c.program)), 0700))
			log, err := os.Create(filepath.Join(root, "stderr.log"))
			must(err)
			defer log.Close()
			h := sessions.Headless{Binary: program, Home: root, Directory: root, Model: "m", Effort: "e", Env: os.Environ()}
			_, err = start(h, "task", log, func() error { return nil }, func(project.Session) error { return nil })
			if (err == nil) != (c.program == sound) || err != nil && !strings.HasSuffix(err.Error(), "exit status 1: "+said) {
				t.Fatal(err)
			}
			during, err := os.ReadFile(filepath.Join(root, "during"))
			must(err)
			after := ""
			for _, f := range []string{"starting", "trying"} {
				if _, err := os.Stat(filepath.Join(app, f)); err == nil {
					after += f + " "
				}
			}
			if string(during) != c.during || after != c.after {
				t.Fatalf("during %q, after %q", during, after)
			}
			if c.program != sound {
				if path, err := os.ReadFile(filepath.Join(app, "starting")); err != nil || string(path) != log.Name()+"\n" {
					t.Fatalf("starting has %q: %v", path, err)
				}
			}
		})
	}
}
