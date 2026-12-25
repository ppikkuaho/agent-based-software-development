package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// The launcher of the journey starts this program as Freehand.
func TestMain(m *testing.M) {
	if os.Getenv("GUI2_TEST_AS") == "freehand" {
		if err := freehand(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(worktest.WithDisk(m.Run))
}

// session makes the folder that Freehand has for a conversation, and holds its
// lock, as during a turn.
func session(home, id, directory string, config map[string]any) (string, *os.File, error) {
	path := filepath.Join(home, "sessions", id)
	err := os.MkdirAll(filepath.Join(path, ".state"), 0700)
	config["workdir"] = directory
	for name, value := range map[string]any{
		"session.json":    map[string]any{"id": id, "cwd": directory, "interactive": false},
		"config.json":     config,
		"transcript.json": map[string]any{"items": []int{0}},
	} {
		data, _ := json.Marshal(value)
		if err == nil {
			err = os.WriteFile(filepath.Join(path, name), data, 0600)
		}
	}
	if err != nil {
		return path, nil, err
	}
	lock, err := os.Create(filepath.Join(path, ".state", "session.lock"))
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	}
	return path, lock, err
}

// freehand is one turn. An implementer commits a file and hands it in from
// another folder, the second one from behind a door. Any other role does nothing.
func freehand() error {
	option := func(name string) string {
		i := slices.Index(os.Args, name)
		if i < 0 {
			return ""
		}
		return os.Args[i+1]
	}
	task, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	id := option("--resume")
	resumed := id != ""
	if !resumed {
		id = fmt.Sprint("agent-", os.Getpid())
	}
	path, lock, err := session(os.Getenv("FREEHAND_HOME"), id, directory, map[string]any{"model": option("--model"), "reasoning_effort": option("--effort")})
	if err != nil {
		return err
	}
	defer lock.Close()
	out := json.NewEncoder(os.Stdout)
	out.Encode(map[string]any{"type": "session", "id": id, "path": path, "resumed": resumed})
	var order struct{ Ticket, Goal string }
	if _, input, found := strings.Cut(string(task), "{"); found {
		_ = json.NewDecoder(strings.NewReader("{" + input)).Decode(&order)
	}
	if order.Ticket == "second" || replied.MatchString(string(task)) {
		if err := behindDoor(path, directory, string(task)); err != nil {
			err = fmt.Errorf("behind the door: %w", err)
			return errors.Join(err, os.WriteFile(filepath.Join(os.Getenv("FREEHAND_HOME"), "failed"), []byte(err.Error()), 0600))
		}
	} else if order.Goal != "" {
		// It hands in within milliseconds, which can be before the runner has
		// recorded whose ticket this is. No real agent is that fast.
		cmd := exec.Command("sh", "-ec", `for i in $(seq 100); do dev wait >/dev/null 2>&1 && break; sleep 0.1; done; echo fine > "$0.txt"; git add .; git commit -qm "$0 is made"; cd /; echo '{"Changes":"a file"}' | dev submit`, order.Ticket)
		cmd.Env = append(os.Environ(), "FREEHAND_SESSION="+path)
		if text, err := cmd.CombinedOutput(); err != nil {
			err = fmt.Errorf("%s: %w: %s", order.Ticket, err, text)
			return errors.Join(err, os.WriteFile(filepath.Join(os.Getenv("FREEHAND_HOME"), "failed"), []byte(err.Error()), 0600))
		}
	}
	// As Freehand notes the end of a turn. Without it the turn counts as cut off.
	if err = errors.Join(os.MkdirAll(filepath.Join(path, "log"), 0700), os.WriteFile(filepath.Join(path, "log", "journal.jsonl"), nil, 0600),
		os.WriteFile(filepath.Join(path, ".state", "meta.json"), []byte(`{"status":"done"}`), 0600)); err != nil {
		return err
	}
	return out.Encode(map[string]any{"type": "result", "session": path, "model": option("--model"), "status": "done"})
}

// From an order to main and to the start of the next one, with nothing but the
// built commands and the processes they start. Each part has tests of its own,
// and none of them sees that one no longer sets off the next, or that something
// outside is needed that no project has: this one has only a repository. The
// second implementer works through a door, see behindDoor.
func TestOrderGetsToMainAndTheNextOneStarts(t *testing.T) {
	seesProcesses(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	bin, workspace, authority := filepath.Join(root, "bin"), filepath.Join(root, "project"), filepath.Join(root, "authority.git")
	run := func(dir, stdin, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(name, args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	must(os.Mkdir(bin, 0700))
	run("", "", "go", "build", "-o", bin, "gui2/cmd/gui2", "gui2/cmd/dev")
	self, err := os.Executable()
	must(err)
	must(os.WriteFile(filepath.Join(bin, "gui2-freehand"), []byte("#!/bin/sh\nGUI2_TEST_AS=freehand '"+self+"' \"$@\"\n"), 0700))
	t.Setenv("HOME", root)
	t.Setenv("FREEHAND_HOME", root)
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	t.Setenv("GUI2_PROJECT", workspace)
	must(os.WriteFile(filepath.Join(root, ".gitconfig"), []byte("[user]\n name = fixture\n email = fixture@example.invalid\n"), 0600))
	run(root, "", "git", "init", "-q", "--bare", "-b", "main", authority)
	run(root, "", "git", "init", "-q", "-b", "main", workspace)
	must(os.WriteFile(filepath.Join(workspace, "pipeline.json"), []byte(`{"fast": {"fine": {"run": "! grep -L fine *.txt | grep ."}}}`), 0600))
	run(workspace, "", "git", "add", ".")
	run(workspace, "", "git", "commit", "-qm", "start")
	run(workspace, "", "git", "push", "-q", authority, "main")

	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "", workspace)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	dir, err := p.Operations()
	must(err)
	settings, err := json.Marshal(map[string]string{"Home": root, "Authority": authority, "Path": bin + ":" + os.Getenv("PATH")})
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0600))
	until := func(what string, happened func() bool) {
		t.Helper()
		for end := time.Now().Add(time.Minute); !happened(); time.Sleep(20 * time.Millisecond) {
			failed, _ := os.ReadFile(filepath.Join(root, "failed"))
			if failed != nil || time.Now().After(end) {
				log, _ := os.ReadFile(filepath.Join(dir, "continue.log"))
				t.Fatalf("not within a minute, or a command failed: %s\n%s\n%s", what, failed, log)
			}
		}
	}
	// The watcher stays for messages that nobody here takes. Whatever else was
	// started ends by itself, and what begins during a pause does nothing.
	defer until("every process has ended", func() bool {
		must(s.Pause(p.Manager, true))
		exec.Command("pkill", "-KILL", "-f", filepath.Join(bin, "gui2")+" watch").Run()
		return exec.Command("pgrep", "-f", root).Run() != nil
	})

	// The planner orders both. There is one place, so the second has to wait.
	// Its turn has ended, and it is in another folder.
	path, lock, err := session(root, "planner", workspace, map[string]any{})
	must(err)
	lock.Close()
	t.Setenv("FREEHAND_SESSION", path)
	for _, ticket := range []string{"first", "second"} {
		order, err := json.Marshal(work.TicketDetail{Ticket: ticket, Title: ticket, Reason: "r", Goal: "g", Boundaries: "b", Sources: "s", Acceptance: "a", Verification: "v"})
		must(err)
		run("/", string(order), filepath.Join(bin, "gui2"), "plan", "detail", workspace)
	}
	planner := project.Session{Home: root, ID: "planner"}
	var asked []work.Message
	until("the second implementer asks the planner", func() bool {
		asked, err = s.Pending(planner)
		must(err)
		return len(asked) > 0
	})
	if asked[0].From == "planner" || !strings.Contains(asked[0].Text, "What does it say?") {
		t.Fatal("the question came as", asked[0])
	}
	run("/", "It says fine.", filepath.Join(bin, "gui2"), "message", "reply", fmt.Sprint(asked[0].ID))
	for _, ticket := range []string{"first", "second"} {
		until(ticket+" is on main", func() bool {
			return exec.Command("git", "-C", authority, "cat-file", "-e", "main:"+ticket+".txt").Run() == nil
		})
	}
	until("both tickets are complete", func() bool {
		open, err := s.Unfinished()
		must(err)
		return len(open) == 0
	})
	if log := run(authority, "", "git", "log", "--first-parent", "--format=%s", "main"); log != "Merge second\nMerge first\nstart" {
		t.Fatal("main has", log)
	}
}

// seesProcesses leaves a test out in the sandbox of this Mac. Nobody is given
// the list of processes there, so pgrep would find that everything has ended.
// The journey also starts a sandbox, and macOS takes none inside another.
func seesProcesses(t *testing.T) {
	t.Helper()
	var ended *exec.ExitError
	if err := exec.Command("pgrep", "-x", "nobody").Run(); errors.As(err, &ended) && ended.ExitCode() > 1 {
		t.Skip("the list of processes is closed here")
	}
}

// Without the helper, nothing but the manager's return lets production go on
// after a crash, and it must not end a pause. The journey never returns. This
// build has no Freehand, so no window opens and the ticket's start fails, which
// the manager is told: that shows that it was tried.
func TestReturnToTheManagerLetsProductionGoOnUnlessPaused(t *testing.T) {
	seesProcesses(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	out, err := exec.Command("go", "build", "-o", root, "gui2/cmd/gui2").CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Setenv("HOME", root)
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)("T")
	must(execution.Settings{Home: root, Path: os.Getenv("PATH")}.Record(p))
	dir, err := p.Operations()
	must(err)
	command := filepath.Join(root, "gui2")
	defer exec.Command("pkill", "-KILL", "-f", command).Run()
	for _, paused := range []bool{true, false} {
		must(s.Pause(p.Manager, paused))
		out, err := exec.Command(command, "resume", p.Workspace).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "private Freehand required") {
			t.Fatal(err, string(out))
		}
		for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			told, err := s.Pending(p.Manager)
			must(err)
			tried := slices.ContainsFunc(told, func(m work.Message) bool { return strings.Contains(m.Text, "Ticket T ") })
			if !paused && tried {
				break
			}
			if paused && exec.Command("pgrep", "-f", command+" ").Run() != nil {
				if log, err := os.ReadFile(filepath.Join(dir, "continue.log")); err != nil || len(log) != 0 {
					t.Fatal("something was tried during a pause", err, string(log))
				}
				break
			}
			if time.Now().After(end) {
				t.Fatal("not within a minute; paused:", paused, told)
			}
		}
	}
}
