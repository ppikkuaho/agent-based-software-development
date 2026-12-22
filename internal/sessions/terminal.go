package sessions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"gui2/internal/project"
)

type Role struct{ Model, Instruction string }

// Open starts the private Freehand entry point, not an arbitrary stock CLI
// that might silently create a replacement. A nil project means exploration.
func Open(p *project.Project, role Role) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	bin := filepath.Dir(binary)
	harness := filepath.Join(bin, "gui2-freehand")
	if _, err := os.Stat(harness); err != nil {
		return fmt.Errorf("private Freehand required: %w", err)
	}
	env := []string{"GUI2_BRIDGE=" + binary, "GUI2_INSTRUCTION=" + role.Instruction, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	args := []string{"--model", role.Model}
	home := os.Getenv("FREEHAND_HOME")
	if p != nil {
		home = p.Manager.Home
		args = append(args, "--resume", p.Manager.ID)
	}
	if home != "" {
		env = append(env, "FREEHAND_HOME="+home)
	}
	stdin, err := os.Stdin.Stat()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" && (stdin.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "" || os.Getenv("TERM") == "dumb") {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		// Terminal starts its own shell, not a child of this one. Carry only
		// the private delivery paths, not the caller's whole environment.
		for _, key := range []string{"GUI2_AUTHORITY", "GUI2_QUEUE_STATE", "GUI2_GO_SDK", "GUI2_GO_MODULES"} {
			if value, ok := os.LookupEnv(key); ok {
				env = append(env, key+"="+value)
			}
		}
		command := []string{"-e", newWindow, cwd, "/usr/bin/env"}
		command = append(command, env...)
		command = append(command, harness)
		command = append(command, args...)
		cmd := exec.Command("/usr/bin/osascript", command...)
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	cmd := exec.Command(harness, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// A non-interactive Claude Code shell needs a terminal. Keep data out of
// AppleScript source and quote each argument for the terminal shell.
const newWindow = `on run argv
 set lineToRun to "cd " & quoted form of (item 1 of argv) & " && "
 repeat with token in rest of argv
  set lineToRun to lineToRun & quoted form of (contents of token) & " "
 end repeat
 tell application "Terminal" to do script lineToRun
end run`
