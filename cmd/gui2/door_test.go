package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

// replied finds the number of a message that answers one.
var replied = regexp.MustCompile(`message (\d+), reply`)

// behindDoor is a turn of an implementer that has the door and nothing else: its
// commands get an environment from nothing, which names another conversation, and
// on a Mac they cannot read the records. In its first turn it asks the planner,
// after a comparison of the door with direct calls. The answer gives it the second.
func behindDoor(path, directory, task string) error {
	home, bin := os.Getenv("FREEHAND_HOME"), filepath.Dir(os.Getenv("GUI2_BRIDGE"))
	place, err := os.MkdirTemp("/tmp", "gui2-door-") // short: the path of a socket has a limit
	if err != nil {
		return err
	}
	defer os.RemoveAll(place)
	door, err := sessions.OpenDoor(filepath.Join(place, "door"))
	if err != nil {
		return err
	}
	defer door.Close()
	h := sessions.Headless{Binary: filepath.Join(bin, "gui2-freehand"), Env: os.Environ()}
	door.Serve(h, project.Session{Home: home, ID: filepath.Base(path)})

	inside := []string{"env", "-i", "HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH"), "GUI2_DOOR=" + filepath.Join(place, "door"),
		"FREEHAND_HOME=" + home, "FREEHAND_SESSION=" + filepath.Join(home, "sessions", "planner"), "GUI2_PROJECT=" + home}
	if runtime.GOOS == "darwin" {
		git, err := exec.Command("git", "-C", directory, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
		if err != nil {
			return err
		}
		inside = append(inside, "sandbox-exec", "-p", fmt.Sprintf(`(version 1) (allow default) (deny file* (subpath %q)) (allow file-read-metadata)
			(allow file* (subpath %q) (subpath %q) (subpath %q) (literal %q))`, home, directory, bin, strings.TrimSpace(string(git)), filepath.Join(home, ".gitconfig")))
	}
	type result struct{ out, err, status string }
	call := func(before []string, env []string, input string, args ...string) result {
		words := append(append([]string{}, before...), args...)
		cmd := exec.Command(words[0], words[1:]...)
		var out, bad bytes.Buffer
		cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = directory, env, strings.NewReader(input), &out, &bad
		cmd.Run()
		return result{out.String(), bad.String(), cmd.ProcessState.String()}
	}
	direct := append(os.Environ(), "FREEHAND_SESSION="+path)
	in := func(input string, args ...string) result { return call(inside, nil, input, args...) }

	if found := replied.FindStringSubmatch(task); found != nil {
		if !strings.Contains(task, "It says fine.") {
			return errors.New("no answer in " + task)
		}
		// Freehand itself stays outside.
		if r := call(nil, direct, "["+found[1]+"]", os.Getenv("GUI2_BRIDGE"), "session-input"); r.status != "exit status 0" {
			return fmt.Errorf("the answer is not taken: %v", r)
		}
		r := in("", "sh", "-ec", `echo fine > second.txt; git add .; git commit -qm "second is made"; cd /; echo '{"Changes":"a file"}' | dev submit`)
		if r.status != "exit status 0" || !strings.Contains(r.out, `"Outcome":"merged"`) {
			return fmt.Errorf("not merged: %v", r)
		}
		return nil
	}

	// A conversation without a ticket, here the planner's, sees nothing of the
	// person's folder, although the process with the door is in it, as a runner is.
	workspace := os.Getenv("GUI2_PROJECT")
	if err = errors.Join(os.Chdir(workspace), os.WriteFile(filepath.Join(workspace, "private-note"), []byte("never committed"), 0600)); err != nil {
		return err
	}
	other, err := sessions.OpenDoor(filepath.Join(place, "other"))
	if err != nil {
		return err
	}
	defer other.Close()
	other.Serve(h, project.Session{Home: home, ID: "planner"})
	if r := in("", "env", "GUI2_DOOR="+filepath.Join(place, "other"), "dev", "run", "--", "sh", "-c", "ls; cat private-note"); r.status != "exit status 1" || r.out != "" || !strings.Contains(r.err, "not a git repository") {
		return fmt.Errorf("dev run without a ticket: %q", r)
	}

	// Until the runner has recorded whose ticket this is.
	for end := time.Now().Add(20 * time.Second); in("", "dev", "wait").status != "exit status 0"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			return fmt.Errorf("dev wait: %v", in("", "dev", "wait"))
		}
	}
	if runtime.GOOS == "darwin" {
		if r := in("", "cat", filepath.Join(path, "session.json")); r.status == "exit status 0" {
			return errors.New("the records can be read")
		}
	}
	for _, c := range []struct {
		input string
		args  []string
	}{
		{"", []string{"dev"}},
		{"", []string{"dev", "nonsense"}},
		{"", []string{"dev", "wait"}},
		{"", []string{"dev", "run", "--", "sh", "-c", "ls; echo \"it's bad\" >&2; exit 3"}},
		{"", []string{"dev", "run", "--", "true"}},
		{`{"Nonsense":"x"}`, []string{"dev", "submit"}},
		{"", []string{"gui2", "message", "--help"}},
		{"", []string{"gui2", "message", "peers"}},
		{"", []string{"gui2", "message", "read", "999"}},
		{"text", []string{"gui2", "message", "send", "nobody"}},
	} {
		a, b := call(nil, direct, c.input, append([]string{filepath.Join(bin, c.args[0])}, c.args[1:]...)...), in(c.input, c.args...)
		if a != b || a.out+a.err == "" {
			return fmt.Errorf("%v\nwithout a door: %q\nwith it: %q", c.args, a, b)
		}
	}
	// What small models call wrongly, from where they call it. The error is all that
	// they see, and nothing is recorded, so also no wait: that needs a message.
	const unsent = "gui2: NOTHING WAS SENT: the text has to come on stdin, not behind the recipient. This form works:\ngui2 message send planner <<'EOF'\nyour text\nEOF\nSend it again before you wait for an answer.\n"
	const undone = "dev: NOTHING WAS DONE: that is no call of dev. The calls are: dev submit, with the report on stdin; dev run -- COMMAND...; dev wait, with nothing behind it. dev --help explains them.\n"
	for _, c := range []struct {
		input, want string
		args        []string
	}{
		{"", unsent, []string{"gui2", "message", "send", "planner", "text"}},
		{"another", unsent, []string{"gui2", "message", "send", "planner", "text"}},
		{" \n\n", unsent, []string{"gui2", "message", "send", "planner"}},
		{"", undone, []string{"dev", "wait", "22"}},
	} {
		if r := in(c.input, c.args...); r != (result{"", c.want, "exit status 1"}) {
			return fmt.Errorf("%v: %q", c.args, r)
		}
	}
	if r := in("", "gui2", "message", "sent"); r.out != "[]\n" {
		return fmt.Errorf("a refused message is recorded: %q", r)
	}
	const words = "gui2: Here only dev and gui2 message work. For anything else ask the planner or the coordinator with gui2 message.\n"
	for _, args := range [][]string{{}, {"--help"}, {"status", home}, {"summary", "--all"}, {"design", "read", home, "x"}, {"submit", home, "message"}, {"session-input"}} {
		if r := in("[]", append([]string{"gui2"}, args...)...); r != (result{"", words, "exit status 1"}) {
			return fmt.Errorf("gui2 %v: %q", args, r)
		}
	}

	if r := in("What does it say?", "gui2", "message", "send", "planner"); r.status != "exit status 0" {
		return fmt.Errorf("asking: %v", r)
	}
	if r := in("", "dev", "wait", "22"); r != (result{"", undone, "exit status 1"}) {
		return fmt.Errorf("waiting for a number: %q", r)
	}
	if r := in("", "dev", "wait"); r.out != "{\"Waiting\":true}\n" {
		return fmt.Errorf("waiting: %v", r)
	}

	// What runs outside ends with its caller, and with the door.
	for _, end := range []func(*exec.Cmd){
		func(cmd *exec.Cmd) { cmd.Process.Kill() },
		func(*exec.Cmd) { door.Close() },
	} {
		note, limit := filepath.Join(place, "pid"), time.Now().Add(20*time.Second)
		os.Remove(note)
		cmd := exec.Command(inside[0], append(inside[1:], "dev", "run", "--", "sh", "-c", "echo $$ > "+note+"; exec sleep 300")...)
		cmd.Dir = directory
		if err := cmd.Start(); err != nil {
			return err
		}
		pid := 0
		for ; pid == 0; time.Sleep(20 * time.Millisecond) {
			text, _ := os.ReadFile(note)
			if pid, _ = strconv.Atoi(strings.TrimSpace(string(text))); time.Now().After(limit) {
				return errors.New("dev run does not begin")
			}
		}
		end(cmd)
		cmd.Wait()
		for ; syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(limit) {
				return fmt.Errorf("process %d of dev run goes on outside", pid)
			}
		}
	}
	return nil
}
