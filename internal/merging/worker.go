package merging

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

//go:embed worker.sh
var script string

var started = regexp.MustCompile(`(?m)^worker: (\S+) (\S+) (\S+)$`)

// How worker.sh ends when a check has an outcome.
const passed, failed, late = 41, 42, 43

// nowhere is no place. The others are the workers by their number, and after
// them this Mac.
const nowhere = -1

// runCheck runs the check in the first place that takes it, and in the one to
// avoid only if no other does. It says how the check ended, and where.
func (m Merger) runCheck(j job, output string, avoid int) (status, place int, err error) {
	log, err := os.Create(output)
	if err != nil {
		return 0, nowhere, err
	}
	defer log.Close()
	return m.offer(j, log, avoid)
}

var lateAtEnd = regexp.MustCompile(`\nThe check did not end within \d+ seconds\.\n+Ran on .*$`)

// Unjudged says that a commit was refused only because checks did not end in
// time in either place, so without a verdict on it. It reads what ended wrote.
func Unjudged(a work.MergeAnswer) bool {
	return a.Outcome == work.NotMerged && len(a.Failed) > 0 && !slices.ContainsFunc(a.Failed, func(f work.FailedCheck) bool {
		return !lateAtEnd.MatchString("\n" + f.Last)
	})
}

// ended says at the end of the output what the check itself cannot know.
func (j job) ended(log io.Writer, status int, where string) (int, error) {
	if status == late {
		fmt.Fprintf(log, "\nThe check did not end within %.0f seconds.", j.limit.Seconds())
		if j.limited {
			fmt.Fprint(log, "\nRun it in your own shell: dev run ends everything after that time.")
		}
	}
	_, err := fmt.Fprintf(log, "\nRan on %s.\n", where)
	return status, err
}

// again is the time between two tries of a dev run to find a place. Each one is
// a connection to every worker.
var again = 5 * time.Second

func (m Merger) offer(j job, log *os.File, avoid int) (status, place int, err error) {
	mac, words := len(m.Workers), []string{"ask"}
	if j.limited {
		words = []string{"run"}
	} else if j.On == "linux" {
		words = append(words, "first") // No other place can do it.
	}
	kept := j.limited && mac > 1 // The first worker is for checks, however many dev runs there are.
	if mac > 0 && j.On != "mac" && !m.sameGo() {
		m.Workers = nil // of this copy
	}
	pause := time.Second
	for began := time.Now(); ; time.Sleep(pause) {
		for _, word := range words {
			for i := range m.Workers {
				if i == avoid || j.On == "mac" || kept && i == 0 {
					continue
				}
				if status, err = m.ask(i, word, j, log); status != 0 || err != nil {
					return status, i, err
				}
			}
		}
		if j.On != "linux" && (avoid != mac || j.On == "mac" || mac == 0) {
			if j.limited {
				lock, err := m.share()
				if err != nil {
					return 0, nowhere, err
				}
				if lock == nil {
					if pause != again {
						fmt.Fprintln(os.Stderr, "No place is free for this command. It waits.")
						pause = again
					}
					continue
				}
				defer lock.Close()
			}
			status, err = m.here(j, log)
			return status, mac, err
		}
		// The worker can have another check of the same change.
		if j.On == "linux" && (mac == 0 || time.Since(began) > j.limit) {
			return 0, nowhere, errors.New("no worker takes the check, which can run only on linux")
		}
		avoid = nowhere
	}
}

// share takes one of the locks for the dev runs of all projects on this Mac, one
// for every four cores. It returns nil if none is free.
func (m Merger) share() (lock *os.File, err error) {
	err = os.MkdirAll(m.Pool, 0700)
	for n := 1; err == nil && lock == nil && n <= max(1, runtime.NumCPU()/4); n++ {
		lock, err = project.Lock(filepath.Join(m.Pool, fmt.Sprintf("mac-%d.lock", n)))
	}
	return lock, err
}

// FirstRuns makes the first run of each fast check of main at every worker whose
// machine has not had one, so that no merge has to bring the files there. Nobody
// waits for it. One without an outcome is made again after a later merge.
func (m Merger) FirstRuns(s *work.Store) error {
	if next, err := s.InLine(); err != nil || next != nil || len(m.Workers) == 0 {
		return err // Whoever merges that one comes here afterwards.
	}
	lock, err := project.Lock(filepath.Join(filepath.Dir(m.Dir), "first.lock"))
	if err != nil || lock == nil {
		return err
	}
	defer lock.Close()
	if !m.sameGo() {
		return nil
	}
	p, wrong, err := m.checks("refs/heads/main")
	if err != nil || wrong != nil {
		return err
	}
	for name, d := range p.Fast {
		if d.On == "mac" {
			continue
		}
		place := filepath.Join(m.Dir, "first", name)
		j, err := m.prepare(place, "refs/heads/main", d, p.limit())
		if err != nil {
			return err
		}
		log, err := os.Create(filepath.Join(place, "output"))
		if err != nil {
			return err
		}
		defer log.Close()
		for i := range m.Workers {
			if _, err = m.ask(i, "first", j, log); err != nil {
				return err
			}
		}
	}
	return nil
}

// take locks the folder of a check, and first ends what a merge that was killed
// left running there: whatever still has the lock from it.
func take(place string) (*os.File, error) {
	file := filepath.Join(place, "running")
	for end := time.Now().Add(5 * time.Second); ; {
		lock, err := project.Lock(file)
		if lock != nil || err != nil {
			return lock, err
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("what an earlier check left running in %s does not end", place)
		}
		// A program that is just being started here has it too, for a moment.
		time.Sleep(200 * time.Millisecond)
		open, _ := exec.Command("lsof", "-w", "-Fpa", file).Output()
		if lock, err = project.Lock(file); lock != nil || err != nil {
			return lock, err
		}
		for _, holder := range holders.FindAllSubmatch(open, -1) {
			// Its group, because Python closes the file for what it starts.
			pid, _ := strconv.Atoi(string(holder[1]))
			group, err := syscall.Getpgid(pid)
			if err == nil && pid != os.Getpid() && group != syscall.Getpgrp() {
				_ = syscall.Kill(-group, syscall.SIGKILL)
			}
		}
	}
}

// holders are the processes that have a file open for writing, as a check has
// its lock. A backup only reads it.
var holders = regexp.MustCompile(`(?m)^p(\d+)\nf.*\nau$`)

// withCaller goes before the script for a dev run, whose input is a pipe that only
// dev run holds. When dev run ends, however it does, the group of the script ends.
const withCaller = "(read; kill -9 0) <&0 &\n"

// here runs the check on this Mac. That of a merge goes on if the merge is killed.
func (m Merger) here(j job, log *os.File) (status int, err error) {
	place, cache, modules := filepath.Dir(j.home), m.Dir, ""
	var words []string // of the sandbox
	if j.closed == "" {
		modules, err = m.modules()
	} else {
		read := []string{j.inputs}
		for _, input := range j.Inputs {
			read = append(read, filepath.Join(m.Inputs, input))
		}
		var in *Inside
		if in, err = m.Enter(j.closed, place, false, read, []string{j.files}, "GUI2_INPUTS="+j.inputs, zone); err == nil {
			defer func() { err = errors.Join(err, in.Leave()) }()
			cache, j.home, words = filepath.Join(m.Dir, j.closed), in.Home, in.Words
		}
	}
	if err != nil {
		return 0, err
	}
	// TMPDIR is not set, because the path of a socket can have only 104 characters.
	cmd := exec.Command("bash", append([]string{"-c", script, "worker.sh", "check", j.files, j.inputs,
		cache, modules, j.home, m.Path, j.Run}, words...)...)
	cmd.Env = []string{"PATH=" + m.Path}
	if j.limited {
		cmd.Args[2] = withCaller + script
		if _, err := cmd.StdinPipe(); err != nil { // Open until the command or this process ends.
			return 0, err
		}
	}
	status, inTime, err := execute(cmd, place, log, j.limit)
	switch {
	case err != nil:
		return 0, err
	case !inTime:
		status = late
	case status != 0:
		status = failed
	default:
		status = passed
	}
	return j.ended(log, status, "this Mac")
}

// clear removes old compiled code from this Mac, wherever the checks ran. A
// failure only goes to the log.
func (m Merger) clear() {
	cmd := exec.Command("bash", "-s", "clear", "", "", m.Dir)
	cmd.Env, cmd.Stdin = []string{"PATH=" + m.Path}, strings.NewReader(script) // An error names the arguments.
	if _, err := run(cmd); err != nil {
		fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), "old compiled code stays:", err)
	}
}

// modules is the folder that the archive of Go modules is unpacked to, or empty
// in a project without one.
func (m Merger) modules() (string, error) {
	if m.Modules == "" {
		return "", nil
	}
	sum, err := digest(m.Modules)
	if err != nil {
		return "", err
	}
	folder := filepath.Join(m.Dir, "modules", sum)
	return filepath.Join(folder, "modules"), m.unpack(folder)
}

// unpack makes the folder of the modules if there is none. Checks that begin
// together share it, so it gets its name only when it is complete.
func (m Merger) unpack(folder string) error {
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(folder), 0700); err != nil {
		return err
	}
	own, err := os.MkdirTemp(filepath.Dir(folder), "new.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(own)
	if _, err = run(exec.Command("tar", "-xzf", m.Modules, "-C", own)); err != nil {
		return err
	}
	if err = os.Rename(own, folder); errors.Is(err, os.ErrExist) {
		return nil // Another check was first.
	}
	return err
}

// execute runs a command to its end, the only one of its place, and ends what
// it leaves running. The status is its exit status, or -1 if it was killed.
func execute(cmd *exec.Cmd, place string, log *os.File, limit time.Duration) (status int, inTime bool, err error) {
	running, err := take(place)
	if err != nil {
		return 0, false, err
	}
	defer running.Close()
	cmd.Stdout, cmd.Stderr = log, log
	cmd.ExtraFiles = []*os.File{running} // Whatever it starts has the lock too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err = cmd.Start(); err != nil {
		return 0, false, err
	}
	end := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	timer := time.AfterFunc(limit, end)
	err = cmd.Wait()
	inTime = timer.Stop()
	end() // what it left running
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return cmd.ProcessState.ExitCode(), inTime, err
}

// ask brings the check to a worker and waits for the outcome. Without one the
// status is 0, whatever the reason. An error is one of this Mac. The word is that
// of worker.sh: "ask", "first" for a machine that is not ready yet, or "run" for a dev run.
func (m Merger) ask(i int, word string, j job, log *os.File) (int, error) {
	said, _ := os.ReadFile(m.worker(i))
	starts := started.FindAllStringSubmatch(string(said), -1)
	if starts == nil {
		return 0, nil
	}
	at := starts[len(starts)-1] // its machine, its folder there and the one that is kept
	args := []string{at[1], "bash", at[2] + "/work/worker.sh", word, at[3]}
	paths := map[string]string{} // by digest
	for _, path := range []string{m.SDK, m.Modules} {
		if path == "" {
			args = append(args, "none")
			continue
		}
		sum, err := digest(path)
		if err != nil {
			return 0, err
		}
		paths[sum], args = path, append(args, sum)
	}
	for n, sum := range j.sums {
		paths[sum], args = filepath.Join(j.inputs, j.Inputs[n]), append(args, sum)
	}
	if j.closed != "" {
		args = append(args, "none") // Another name for "ready": its cache is another one, and still empty.
	}
	ctx, cancel := context.WithCancel(context.Background())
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
	// The limit begins here: a slow line says nothing about the check.
	defer time.AfterFunc(j.limit+time.Minute, cancel).Stop()
	text, _ := io.ReadAll(answer)
	_ = cmd.Wait()
	status := cmd.ProcessState.ExitCode()
	if err != nil || status < passed || status > late {
		return 0, nil
	}
	if _, err = log.Write(bytes.TrimLeft(text, "\n")); err != nil {
		return 0, err
	}
	return j.ended(log, status, at[1])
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
	small := map[string]string{"run": j.Run, "limit": strconv.Itoa(int(j.limit.Seconds())), "worker.sh": script}
	if j.closed != "" {
		small["closed"] = j.closed
	}
	for name, text := range small {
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

// worker is where the client of this entry in the list writes, for as long
// as its job is in the pool: also where the job is each time that it starts.
func (m Merger) worker(i int) string { return filepath.Join(m.Pool, fmt.Sprintf("worker-%d.log", i)) }

// shared is the one list of workers. The first project that names any writes it.
func shared(pool string, own []string) (list []string, err error) {
	path := filepath.Join(pool, "workers.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if len(own) == 0 {
			return nil, nil
		}
		mine := fmt.Sprintf("%s.%d", path, os.Getpid())
		data, _ = json.Marshal(own)
		if err = errors.Join(os.MkdirAll(pool, 0700), os.WriteFile(mine, data, 0600)); err != nil {
			return nil, err
		}
		defer os.Remove(mine)
		if err = os.Link(mine, path); err == nil || errors.Is(err, os.ErrExist) { // Another project may have been first.
			data, err = os.ReadFile(path)
		}
	}
	if err == nil {
		err = json.Unmarshal(data, &list)
	}
	return list, err
}

// A check has to say the same on both systems. Without a Go in the archive there
// is nothing to compare. The worker does not know: it serves every project.
const compareGo = `test -n "$0" && command -v go >/dev/null || exit 0
there=$(tar -xzOqf "$0" go/VERSION 2>/dev/null | head -n 1)
test -z "$there" || test "$there" = "$(go env GOVERSION)" || { echo "$0 holds another version of Go than the installed one" >&2; exit 1; }`

// sameGo says whether workers can be asked, and on stderr why not.
func (m Merger) sameGo() bool {
	_, err := run(exec.Command("sh", "-c", compareGo, m.SDK))
	if err != nil {
		fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), "no worker is asked:", err)
	}
	return err == nil
}

// StartWorkers sends the pool one job for each worker that it does not have. It
// does not wait for it.
func (m Merger) StartWorkers() error {
	folder := filepath.Join(m.Pool, "worker") // The pool keeps one folder on a machine for what is sent from here.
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
// place that takes it, and with the inputs of all fast checks. It says whether the
// command passed. With a mistake in pipeline.json the command does not start.
func (m Merger) RunCommand(root, command string, out io.Writer) (bool, error) {
	place, err := os.MkdirTemp(m.Runs, "gui2-run-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(place)
	if place, err = filepath.EvalSymlinks(place); err != nil { // The sandbox opens only real paths.
		return false, err
	}
	index, tree := filepath.Join(place, "worktree"), ""
	// Without the checkout's own list, add leaves out what is tracked and also ignored.
	// The settings of the checkout may not start a program for it.
	list := project.Git("-c", "core.fsmonitor=false", "ls-files", "-s", "-z")
	list.Dir = root
	tracked, err := run(list)
	if err == nil {
		_, err = m.files(root, index, tracked, "update-index", "-z", "--index-info")
	}
	if err == nil {
		_, err = m.files(root, index, "", "add", "-A")
	}
	if err == nil {
		tree, err = m.files(root, index, "", "write-tree")
	}
	if err != nil {
		return false, err
	}
	p, wrong, err := m.checks(tree)
	if err != nil {
		return false, err
	}
	if wrong != nil && wrong != errNoChecks { // Without a check there are no inputs to lose.
		return false, fmt.Errorf("dev run did not start the command: %w. Correct the file first; without it the command would not get the inputs of the checks.", wrong)
	}
	d := definition{Run: command, On: p.goOn}
	for _, check := range p.Fast {
		d.Inputs = append(d.Inputs, check.Inputs...)
	}
	slices.Sort(d.Inputs)
	d.Inputs = slices.Compact(d.Inputs)
	j, err := m.prepare(place, tree, d, p.limit())
	if err != nil {
		return false, err
	}
	if j.limited = true; j.closed != "" {
		j.closed = ForAgents // It runs whatever an agent likes.
	}
	output := filepath.Join(place, "output")
	status, _, err := m.runCheck(j, output, nowhere)
	if err != nil {
		return false, err
	}
	text, err := os.ReadFile(output)
	if err == nil {
		_, err = out.Write(text)
	}
	return status == passed, err
}
