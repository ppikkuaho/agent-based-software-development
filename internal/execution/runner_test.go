package execution_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// A regular but nonexecutable launcher exercises exec itself. A process
// returning without a session event must not get the same treatment.
func TestWorkerNonStart(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	order, orders := worktest.Production(t, p, s, 1), map[string]string{}
	for _, id := range []string{"T", "U"} {
		orders[id] = order(id)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = p.Workspace
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "--allow-empty", "-m", "test")
	tip := git("rev-parse", "HEAD")
	must(os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	bin := t.TempDir()
	launcher := filepath.Join(bin, "gui2-freehand")
	for _, name := range []string{"gui2-freehand", "dev", "sdk", "modules"} {
		must(os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0600))
	}
	r := execution.Runner{Project: p, Bin: bin, Settings: execution.Settings{Home: home, SDK: filepath.Join(bin, "sdk"), Modules: filepath.Join(bin, "modules")}}
	at := func(base string) func() (string, error) { return func() (string, error) { return base, nil } }
	if _, err = r.Start("T", orders["T"], at(strings.Repeat("a", len(tip)))); err == nil {
		t.Fatal("missing base")
	}
	var failed *sessions.StartFailure
	for _, ticket := range []string{"U", "U", "T"} {
		if _, err = r.Start(ticket, orders[ticket], at(tip)); !errors.As(err, &failed) {
			t.Fatalf("%s could not retry after definite non-start: %v", ticket, err)
		}
	}
	state, err := work.Inspect(p)
	must(err)
	if len(state.Attempts) != 0 {
		t.Fatal("non-start still charged")
	}
	must(os.Chmod(launcher, 0700))
	// What a claim waited for can land at the last moment. The checkout must
	// have it, so main is read only once the ticket is claimed.
	run, err := r.Start("T", orders["T"], func() (string, error) {
		state, err := work.Inspect(p)
		if err != nil || len(state.Attempts) != 1 {
			t.Fatal("read main before the claim", state.Attempts, err)
		}
		git("-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "--allow-empty", "-m", "prerequisite")
		tip = git("rev-parse", "HEAD")
		return tip, nil
	})
	if err == nil || !strings.Contains(err.Error(), "no session event") || run.Workspace.Base != tip {
		t.Fatal(run.Workspace, err)
	}
	if _, err = s.Take("U", orders["U"]); !errors.Is(err, work.ErrCapacity) {
		t.Fatal("unknown launch freed slot", err)
	}
	if _, err = s.Take("T", orders["T"]); !errors.Is(err, work.ErrOwned) {
		t.Fatal("unknown launch repeated", err)
	}
}
