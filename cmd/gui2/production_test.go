package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/work"
)

// Production refuses a folder that it could not build on, says why, and has
// begun nothing: after the manager has put it right, the same command begins.
// What the manager's process names stays as it is.
func TestProductionBeginsWithTheCommitThatIsCheckedOut(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	home := filepath.Join(root, ".local/share/gui2/freehand")
	t.Setenv("FREEHAND_HOME", "")
	t.Setenv("GUI2_AUTHORITY", "")
	t.Setenv("GUI2_GO_SDK", filepath.Join(root, "sdk"))
	t.Setenv("GUI2_GO_MODULES", filepath.Join(root, "modules"))
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	path := filepath.Join(home, "sessions", "manager")
	must(os.MkdirAll(path, 0700))
	must(os.WriteFile(filepath.Join(path, "session.json"), []byte(`{"id":"manager","cwd":"/","interactive":true}`), 0600))
	t.Setenv("FREEHAND_SESSION", path)
	workspace := filepath.Join(root, "project")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", workspace, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "", workspace)
	must(err)
	ref, err := p.Retain("Build it.")
	must(err)
	request, err := json.Marshal(work.Production{AssignmentRevision: ref, VerificationRef: "v", AuthorizationRef: "a"})
	must(err)
	begin := func() error {
		t.Helper()
		in := filepath.Join(root, "request")
		must(os.WriteFile(in, request, 0600))
		f, err := os.Open(in)
		must(err)
		defer f.Close()
		old := os.Stdin
		os.Stdin = f
		defer func() { os.Stdin = old }()
		return production([]string{"begin", workspace})
	}
	refused := func(reason string) {
		t.Helper()
		if err := begin(); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("not refused with %q: %v", reason, err)
		}
		if _, err := execution.ReadSettings(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("begun all the same", err)
		}
	}
	refused("no Git repository")
	git("init", "-q", "-b", "other")
	refused("no commit")
	git("commit", "-q", "--allow-empty", "-m", "one")
	refused(`"other"`)
	git("branch", "-m", "main")
	must(begin())
	set, err := execution.ReadSettings(p)
	must(err)
	dir, err := p.Operations()
	must(err)
	if set.Authority != filepath.Join(dir, "authority.git") || set.Home != home || set.Path != os.Getenv("PATH") {
		t.Fatalf("%+v", set)
	}
	if main := git("--git-dir", set.Authority, "rev-parse", "main"); main != git("rev-parse", "HEAD") {
		t.Fatal("main is at", main)
	}

	// Set up by the script: the repository that the environment names.
	must(os.Remove(filepath.Join(dir, "settings.json")))
	named := filepath.Join(root, "named.git")
	t.Setenv("GUI2_AUTHORITY", named)
	must(begin())
	if set, err = execution.ReadSettings(p); err != nil || set.Authority != named {
		t.Fatal(set.Authority, err)
	}
}
