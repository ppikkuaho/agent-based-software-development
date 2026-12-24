package sessions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gui2/internal/project"
)

type Role struct {
	Name, Model, Effort, Cache, Instruction string
	CompactAt                               int
}

// Env is what Freehand reads anew at the start of each of its processes.
func (r Role) Env() (env []string) {
	if r.Cache != "" {
		env = append(env, "CLAUDE_CODE_PROMPT_CACHE_TTL="+r.Cache)
	}
	if r.CompactAt != 0 {
		env = append(env, fmt.Sprintf("GUI2_COMPACT_AT=%d", r.CompactAt))
	}
	return env
}

// A manager's terminal belongs to a private tmux server, one per Freehand
// home. A window only shows it, so closing the window leaves the manager
// running. Its tmux session carries the Freehand session ID.
func terminals(home string, args ...string) []string {
	return append([]string{"tmux", "-S", filepath.Join(home, "gui2-tmux"), "-f", "/dev/null", "-u"}, args...)
}

func tmux(args []string) *exec.Cmd {
	cmd := exec.Command(args[0], args[1:]...)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "TMUX=") { // the user's own tmux is another server
			cmd.Env = append(cmd.Env, v)
		}
	}
	return cmd
}

// Stop ends the manager until the user resumes it. Nothing else starts one.
func Stop(manager project.Session) error {
	out, err := tmux(terminals(manager.Home, "kill-session", "-t", "="+manager.ID)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("manager is not running: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Open shows a running manager, or starts the private Freehand entry point for
// its conversation, never an arbitrary stock CLI that might silently create a
// replacement. An idle manager of another build ends first and goes on in the
// one in use. A nil project means exploration.
func Open(p *project.Project, role Role) error {
	bin, err := OwnFolder()
	if err == nil {
		bin, err = StartFolder(bin)
	}
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	home, err := freehandHome()
	if p != nil {
		home, err = p.Manager.Home, nil
	}
	if err != nil {
		return err
	}
	running := p != nil && isRunning(p.Manager)
	if running && !isOf(p.Manager, bin) {
		if err = signalEnd(p.Manager); err != nil {
			return err
		}
		for end := time.Now().Add(2 * time.Second); running && time.Now().Before(end); running = isRunning(p.Manager) {
			time.Sleep(50 * time.Millisecond)
		}
	}
	var args []string
	if running {
		// Coming back reads the current steering again, as a new start would.
		if err = SignalReturn(p.Manager); err != nil {
			return err
		}
		args = terminals(home, "attach-session", "-t", "="+p.Manager.ID)
	} else if args, err = start(p, role, home, cwd, bin); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" && (!onTerminal() || os.Getenv("TERM") == "" || os.Getenv("TERM") == "dumb") {
		// Terminal starts its own shell, not a child of this one.
		command := []string{"-e", newWindow, cwd, "/usr/bin/env", "-u", "TMUX", "PATH=" + os.Getenv("PATH")}
		cmd := exec.Command("/usr/bin/osascript", append(command, args...)...)
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	cmd := tmux(args)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func isRunning(manager project.Session) bool {
	return tmux(terminals(manager.Home, "has-session", "-t", "="+manager.ID)).Run() == nil
}

// isOf says whether the manager's terminal was started from this build folder.
func isOf(manager project.Session, bin string) bool {
	out, err := tmux(terminals(manager.Home, "show-environment", "-t", "="+manager.ID, "GUI2_BRIDGE")).Output()
	return err == nil && strings.TrimSpace(string(out)) == "GUI2_BRIDGE="+filepath.Join(bin, "gui2")
}

// An agent's shell often has /dev/null here, which is a character device too.
func onTerminal() bool {
	cmd := exec.Command("/bin/test", "-t", "0")
	cmd.Stdin = os.Stdin
	return cmd.Run() == nil
}

func start(p *project.Project, role Role, home, cwd, bin string) ([]string, error) {
	harness := filepath.Join(bin, "gui2-freehand")
	if _, err := os.Stat(harness); err != nil {
		return nil, fmt.Errorf("private Freehand required: %w", err)
	}
	if err := (Headless{Home: home}).Refused(); err != nil {
		return nil, err
	}
	// The window looks and types like Freehand alone: no status line, no
	// prefix key taken from it, and the wheel scrolls back.
	args := terminals(home, "start-server", ";", "set", "-g", "status", "off", ";", "set", "-g", "prefix", "None", ";",
		"set", "-g", "mouse", "on", ";", "set", "-g", "history-limit", "50000", ";", "set", "-s", "escape-time", "10", ";",
		"new-session", "-c", cwd)
	if p != nil {
		args = append(args, "-s", p.Manager.ID)
	}
	// The server keeps the environment of its first caller, so say which
	// private paths belong to this manager, an empty one for each that it has
	// not. So none of another manager's is carried over.
	env := []string{"FREEHAND_HOME=" + home, "GUI2_BRIDGE=" + filepath.Join(bin, "gui2"), "GUI2_INSTRUCTION=" + role.Instruction,
		"GUI2_TMUX=" + filepath.Join(home, "gui2-tmux")}
	env = append(env, role.Env()...)
	for _, key := range []string{"GUI2_AUTHORITY", "GUI2_GO_SDK", "GUI2_GO_MODULES"} {
		env = append(env, key+"="+os.Getenv(key))
	}
	for _, v := range env {
		args = append(args, "-e", v)
	}
	// tmux ignores a PATH given with -e and takes its caller's.
	args = append(args, "--", "/usr/bin/env", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), harness, "--model", role.Model, "--effort", role.Effort)
	if p != nil {
		args = append(args, "--resume", p.Manager.ID)
	}
	return args, nil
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
