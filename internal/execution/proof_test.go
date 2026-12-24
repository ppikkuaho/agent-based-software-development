package execution

import (
	"errors"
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
	const refuses = `echo '{"type":"result","status":"error","summary":"The login m has no saved key."}'; exit 2`
	for _, c := range []struct {
		name, program, current string
		trying                 bool
		during, after          string // the files while Freehand starts, and at the end
	}{
		{"sound", sound, "new", true, "starting trying ", ""},
		{"broken", broken, "new", true, "starting trying ", "starting trying "},
		{"refused", refuses, "new", true, "starting trying ", "trying "},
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
			must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
			look := `for f in starting trying; do test ! -e "` + app + `/$f" || printf '%s ' $f; done`
			program := filepath.Join(app, "new", "gui2-freehand")
			must(os.WriteFile(program, []byte(fmt.Sprintf("#!/bin/sh\n(%s) > '%s/during'\n%s\n", look, root, c.program)), 0700))
			log, err := os.Create(filepath.Join(root, "stderr.log"))
			must(err)
			defer log.Close()
			h := sessions.Headless{Binary: program, Home: root, Directory: root, Model: "m", Effort: "e", Env: os.Environ()}
			_, err = start(h, "task", log, func() error { return nil }, func(project.Session) error { return nil })
			// Nothing has begun, so a ticket is free again, and its reason is Freehand's.
			var failed *sessions.StartFailure
			if c.program == refuses && errors.As(err, &failed) && err.Error() == "The login m has no saved key." {
				err = nil
			}
			if (err == nil) != (c.program != broken) || err != nil && !strings.HasSuffix(err.Error(), "exit status 1: "+said) {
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
			if c.program == broken {
				if path, err := os.ReadFile(filepath.Join(app, "starting")); err != nil || string(path) != log.Name()+"\n" {
					t.Fatalf("starting has %q: %v", path, err)
				}
			}
		})
	}
}

// Freehand would not say that an agent went to another maker, or to a paid key.
// The build on trial must not be turned back for it. A named login has to reach
// Freehand, and a turn that does not name the login of its conversation ends.
func TestNoAgentStartsElsewhereUnseen(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	app := filepath.Join(root, "app")
	must(os.MkdirAll(filepath.Join(app, "new"), 0700))
	must(os.Symlink("new", filepath.Join(app, "current")))
	must(os.WriteFile(filepath.Join(app, "trying"), []byte("old\n"), 0600))
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"openai-responses"}`), 0600))
	program := filepath.Join(app, "new", "gui2-freehand")
	must(os.WriteFile(program, []byte(`#!/bin/sh
echo "$*" >> "$FREEHAND_HOME/ran"; d=$FREEHAND_HOME/sessions/s; mkdir -p "$d"
echo '{"items":[{}]}' > "$d/transcript.json"
echo '{"id":"s","cwd":"'"$PWD"'","interactive":false}' > "$d/session.json"
echo '{"model":"m","reasoning_effort":"e","workdir":"'"$PWD"'","connection":"other-plan"}' > "$d/config.json"
echo '{"type":"session","id":"s","path":"'"$d"'","resumed":'$(test "$8" = --resume && echo true || echo false)'}'
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`), 0700))
	log, err := os.Create(filepath.Join(root, "stderr.log"))
	must(err)
	defer log.Close()
	h := sessions.Headless{Binary: program, Home: root, Directory: root, Model: "m", Effort: "e", Env: os.Environ()}
	run := func(h sessions.Headless) error {
		_, err := start(h, "task", log, func() error { return nil }, func(project.Session) error { return nil })
		return err
	}
	var failed *sessions.StartFailure
	if err = run(h); !errors.As(err, &failed) || !strings.HasPrefix(err.Error(), sessions.Unanswered) || !strings.Contains(err.Error(), "not Claude's") {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(app, "starting")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the build is blamed", err)
	}
	h.Connection = "other-plan"
	must(run(h))
	h.Resume = &project.Session{Home: root, ID: "s"}
	must(run(h))
	h.Connection = ""
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	if err = run(h); err == nil || !strings.Contains(err.Error(), `has the login "other-plan"`) {
		t.Fatal(err)
	}
	const begin = "--model m --effort e -p - --json "
	if ran, err := os.ReadFile(filepath.Join(root, "ran")); err != nil || string(ran) != begin+"--connection other-plan\n"+begin+"--resume s\n" {
		t.Fatalf("%q %v", ran, err)
	}
}
