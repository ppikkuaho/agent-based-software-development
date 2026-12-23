package development

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed command.sh
var commandScript string

// Command is what to run at a commit. On is
// the place: empty for any Linux machine of the pool, or "mac". Inputs are
// names of plain files in the folder that holds the Go SDK.
type Command struct {
	On     string   `json:",omitempty"`
	Inputs []string `json:",omitempty"`
	Run    []string
}

type input struct{ name, path string }

// valid reports what is wrong with the command itself, on any machine.
func (what *Command) valid() error {
	if len(what.Run) == 0 || what.Run[0] == "" {
		return errors.New("no command given")
	}
	if what.On != "" && what.On != "mac" {
		return fmt.Errorf("unknown place %q: mac, or none for any Linux machine", what.On)
	}
	for _, name := range what.Inputs {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\r\n") {
			return fmt.Errorf("input %q is not the name of a file beside the Go SDK", name)
		}
	}
	return nil
}

func once(list []string) []string {
	var all []string
	for _, name := range list {
		if !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	return all
}

// inputs names what the job needs beside the commit, as in its manifest. For
// a command they are sent as they are, so each must be a plain file.
func (c GoCheck) inputs(what *Command) ([]input, error) {
	if what == nil {
		return []input{{"go.tar.gz", c.SDK}, {"modules.tar.gz", c.Modules}}, nil
	}
	if err := what.valid(); err != nil {
		return nil, err
	}
	var all []input
	add := func(path string) error {
		name := filepath.Base(path)
		for _, other := range all {
			if other.path == path {
				return nil
			}
			if other.name == name {
				return fmt.Errorf("two inputs are called %s", name)
			}
		}
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("input %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("input %s is not a plain file", name)
		}
		all = append(all, input{name, path})
		return nil
	}
	tools := []string{c.SDK, c.Modules}
	if what.On == "mac" { // It has its own Go.
		tools = tools[1:]
	}
	for _, path := range tools {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			err = add(real)
		}
		if err != nil {
			return nil, err
		}
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(c.SDK))
	if err != nil {
		return nil, err
	}
	for _, name := range what.Inputs {
		if err = add(filepath.Join(folder, name)); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// pack writes the commit and its files, without history. Unlike an archive it
// keeps the commit's ID and does not obey export-ignore or export-subst.
func pack(root, revision, path string) error {
	objects, err := git(root, "--no-replace-objects", "rev-list", "--objects", "--no-object-names", "--no-walk", revision)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cmd := exec.Command("git", "--no-replace-objects", "pack-objects", "-q", "--stdout")
	cmd.Dir, cmd.Stdin, cmd.Stdout = root, strings.NewReader(objects+"\n"), out
	if err = errors.Join(cmd.Run(), out.Close()); err != nil {
		return fmt.Errorf("pack %s: %w", revision, err)
	}
	return nil
}

func (r *request) commandArgs(script string) []string {
	args := []string{"bash", "-ec", script, "dev check", r.Format, r.Revision, strconv.FormatInt(r.Storage.ScratchMiB, 10)}
	args = append(append(args, r.ToolNames...), strconv.Itoa(len(r.Command.Inputs)))
	return append(append(args, r.Command.Inputs...), r.Command.Run...)
}

var fullDisk = regexp.MustCompile(`(?i)\b(no space left on device|disk quota exceeded)\b`)

// collectCommand reads the two receipts of the worker: one from before the
// command, one with its status. Nothing else decides, not how the job ended.
func collectCommand(job string, r *Result) error {
	log, err := os.ReadFile(filepath.Join(job, "job.log"))
	if err != nil {
		return fmt.Errorf("%w: %w", errPoolExit, err)
	}
	r.Log = filepath.Join(job, "job.log")
	// The pool can start a job again, for want of memory, and the log keeps
	// every start. The files in out are only those of the start that ended.
	said := string(log)
	if marker := "gui2: command starts at " + r.Revision + "\n"; strings.Contains(said, marker) {
		said = said[strings.LastIndex(said, marker)+len(marker):]
	}
	r.LastLines = lastLines(said, 20)
	unavailable := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", errPoolExit, fmt.Sprintf(format, args...))
	}
	receipt, err := os.ReadFile(filepath.Join(job, "out", "started"))
	if err != nil || !strings.HasPrefix(string(receipt), filepath.Base(job)+"\n") || !strings.Contains(string(receipt), "\n"+r.Revision+"\n") {
		return unavailable("the command was not started: %s", strings.Join(lastLines(said, 3), "; "))
	}
	r.Environment = strings.TrimSpace(string(receipt))
	if sent, err := os.ReadFile(filepath.Join(job, "out", "inputs.sha256")); err != nil || string(sent) != r.Inputs {
		return unavailable("the job had other inputs than were sent")
	}
	data, err := os.ReadFile(filepath.Join(job, "out", "command.exit"))
	if err != nil {
		return unavailable("the command was started, but there is no receipt of its end")
	}
	exit, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || exit < 0 {
		return unavailable("unreadable exit status %q", data)
	}
	r.Exit = &exit
	switch {
	case exit == 0:
		r.Outcome = "pass"
		return nil
	case exit == 137 || exit == 143:
		return unavailable("the command was killed (exit %d)", exit)
	case fullDisk.MatchString(said):
		return unavailable("exit %d, and the log reports a full disk", exit)
	}
	r.Outcome = "fail"
	reason := fmt.Sprintf("exit %d", exit)
	if exit == 126 {
		reason += ": the command cannot be run"
	} else if exit == 127 {
		reason += ": command not found"
	}
	r.Failures = []string{reason}
	return nil
}

func lastLines(text string, n int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	lines = slices.Clone(lines[max(0, len(lines)-n):])
	for i, line := range lines {
		if len(line) > 500 {
			lines[i] = strings.ToValidUTF8(line[:500], "") + "…"
		}
	}
	return lines
}
