package merging

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gui2/internal/project"
)

//go:embed worker.sh
var script string

var started = regexp.MustCompile(`(?m)^worker: (\S+) (\S+) (\S+)$`)

// How worker.sh ends when a check has an outcome.
const passed, failed, late = 41, 42, 43

// runCheck runs the check in the first place that takes it, a worker or this Mac.
func (m Merger) runCheck(j job, output string) (bool, error) {
	log, err := os.Create(output)
	if err != nil {
		return false, err
	}
	defer log.Close()
	status, err := m.offer(j, log)
	if err == nil && status == late {
		_, err = fmt.Fprintf(log, "\nThe check did not end within %.0f seconds.\n", j.limit.Seconds())
	}
	return status == passed, err
}

func (m Merger) offer(j job, log *os.File) (int, error) {
	for began := time.Now(); ; time.Sleep(time.Second) {
		for i := range m.Workers {
			if j.On == "mac" {
				break
			}
			if status, err := m.ask(i, j, log); status != 0 || err != nil {
				return status, err
			}
		}
		if j.On != "linux" {
			return m.here(j, log)
		}
		// The worker can have another check of the same change.
		if len(m.Workers) == 0 || time.Since(began) > j.limit {
			return 0, errors.New("no worker takes the check, which can run only on linux")
		}
	}
}

// here runs the check on this Mac.
func (m Merger) here(j job, log *os.File) (int, error) {
	modules := filepath.Join(m.Dir, "modules")
	if err := os.MkdirAll(modules, 0700); err != nil {
		return 0, err
	}
	if _, err := run(exec.Command("tar", "-xzf", m.Modules, "-C", modules)); err != nil {
		return 0, err
	}
	// Short, because the path of a socket in it can have only 104 characters.
	tmp, err := os.MkdirTemp("/tmp", "gui2-check-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	if err = errors.Join(os.Mkdir(filepath.Join(tmp, "home"), 0700), os.Mkdir(filepath.Join(tmp, "tmp"), 0700)); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), j.limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", script, "worker.sh", "check", j.files, j.inputs,
		m.Dir, filepath.Join(modules, "modules"), tmp, m.Path, j.Run)
	cmd.Stdout, cmd.Stderr, cmd.Env = log, log, []string{"PATH=" + m.Path}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what it left running
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return late, nil
	case errors.As(err, &exit):
		return failed, nil
	}
	return passed, err
}

// ask brings the check to a worker and waits for the outcome. Without one the
// status is 0, whatever the reason. An error is one of this Mac.
func (m Merger) ask(i int, j job, log *os.File) (int, error) {
	said, _ := os.ReadFile(m.worker(i))
	starts := started.FindAllStringSubmatch(string(said), -1)
	if starts == nil {
		return 0, nil
	}
	at := starts[len(starts)-1] // its machine, its folder there and the one that is kept
	args := []string{at[1], "bash", at[2] + "/work/worker.sh", "ask", at[3]}
	paths := map[string]string{} // by digest
	for _, path := range []string{m.SDK, m.Modules} {
		sum, err := digest(path)
		if err != nil {
			return 0, err
		}
		paths[sum], args = path, append(args, sum)
	}
	for n, sum := range j.sums {
		paths[sum], args = filepath.Join(j.inputs, j.Inputs[n]), append(args, sum)
	}
	ctx, cancel := context.WithTimeout(context.Background(), j.limit+time.Minute)
	defer cancel()
	// A connection of its own notices a lost machine as soon as the worker's sign of life would.
	cmd := exec.CommandContext(ctx, "ssh", append([]string{"-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "ConnectTimeout=2",
		"-o", "ServerAliveInterval=2", "-o", "ServerAliveCountMax=2"}, args...)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	answer := bufio.NewReader(out)
	var missing []string
	line, err := answer.ReadString('\n')
	for ; err == nil && line != "\n"; line, err = answer.ReadString('\n') {
		missing = append(missing, strings.TrimSpace(line))
	}
	if err == nil {
		err = j.send(in, at[3], missing, paths)
	}
	in.Close()
	text, _ := io.ReadAll(answer)
	_ = cmd.Wait()
	status := cmd.ProcessState.ExitCode()
	if err != nil || status < passed || status > late {
		return 0, nil
	}
	_, err = log.Write(bytes.TrimLeft(text, "\n"))
	return status, err
}

// send writes what the worker needs. What it carries is the files, and the
// inputs that the machine does not have.
func (j job) send(to io.Writer, kept string, missing []string, paths map[string]string) (err error) {
	w := tar.NewWriter(to)
	add := func(h tar.Header, from io.Reader) {
		if h.Mode = 0600; err == nil {
			err = w.WriteHeader(&h)
		}
		if err == nil {
			_, err = io.Copy(w, from)
		}
	}
	for name, text := range map[string]string{"run": j.Run, "limit": strconv.Itoa(int(j.limit.Seconds())), "worker.sh": script} {
		add(tar.Header{Name: name, Size: int64(len(text))}, strings.NewReader(text))
	}
	for n, input := range j.Inputs {
		add(tar.Header{Typeflag: tar.TypeSymlink, Name: "inputs/" + input, Linkname: kept + "/inputs/" + j.sums[n]}, strings.NewReader(""))
	}
	for _, sum := range missing {
		data, e := os.ReadFile(paths[sum])
		err = errors.Join(err, e)
		add(tar.Header{Name: "new/" + sum, Size: int64(len(data))}, bytes.NewReader(data))
	}
	if err == nil {
		err = errors.Join(w.AddFS(os.DirFS(filepath.Dir(j.files))), w.Close())
	}
	return err
}

// worker is where the client of this entry in the settings writes, for as long
// as its job is in the pool: also where the job is each time that it starts.
func (m Merger) worker(i int) string { return filepath.Join(m.Dir, fmt.Sprintf("worker-%d.log", i)) }

// A check has to say the same on both systems.
const sameGo = `command -v go >/dev/null || exit 0
test "$(tar -xzOqf "$0" go/VERSION | head -n 1)" = "$(go env GOVERSION)" || { echo "it holds another version of Go than the installed one" >&2; exit 1; }`

// StartWorkers sends the pool one job for each worker that it does not have. It
// does not wait for it.
func (m Merger) StartWorkers() error {
	folder := filepath.Join(m.Dir, "worker") // The pool keeps one folder on a machine for what is sent from here.
	if len(m.Workers) == 0 {
		return nil
	}
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, "worker.sh"), []byte(script), 0600); err != nil {
		return err
	}
	for i, place := range m.Workers {
		lock, err := project.Lock(m.worker(i) + ".lock")
		if err != nil {
			return err
		}
		if lock == nil {
			continue
		}
		defer lock.Close()
		if _, err = run(exec.Command("sh", "-c", sameGo, m.SDK)); err != nil {
			return err
		}
		log, err := os.Create(m.worker(i))
		if err != nil {
			return err
		}
		defer log.Close()
		cmd := exec.Command("offload", place, "--project", "gui2", "-n", "gui2-worker", "--class", "background", "--resumable",
			"--ncpus", "4", "--mem", "1G", "--wait-for-memory", "--", "bash", "worker.sh", "work")
		// The client has the lock until its job has ended.
		cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = folder, log, log, []*os.File{lock}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err = cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
	}
	return nil
}

// RunCommand runs a command with the files of a worktree as they are, in the first
// place that takes it. It says whether the command passed.
func (m Merger) RunCommand(root, command string, out io.Writer) (bool, error) {
	place, err := os.MkdirTemp("", "gui2-run-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(place)
	index, tree := filepath.Join(place, "worktree"), ""
	if _, err = m.files(root, index, "", "add", "-A"); err == nil {
		tree, err = m.files(root, index, "", "write-tree")
	}
	if err != nil {
		return false, err
	}
	p, _, err := m.checks(tree) // Only for the budget.
	if err != nil {
		return false, err
	}
	j, err := m.prepare(place, tree, definition{Run: command}, p.limit())
	if err != nil {
		return false, err
	}
	output := filepath.Join(place, "output")
	passed, err := m.runCheck(j, output)
	if err != nil {
		return false, err
	}
	text, err := os.ReadFile(output)
	if err == nil {
		_, err = out.Write(text)
	}
	return passed, err
}
