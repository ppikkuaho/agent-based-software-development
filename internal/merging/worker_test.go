package merging

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"gui2/internal/work"
)

// No test waits as long for a place as a dev run does.
func init() { again = 50 * time.Millisecond }

// Apart runs a test in a process of its own, beside the others. They mostly
// wait for other programs, and each needs its own HOME or PATH, which t.Setenv
// refuses beside another test. It says true where the test has nothing to do.
func Apart(t *testing.T) bool {
	t.Helper()
	if os.Getenv("APART") == t.Name() {
		return false
	}
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "APART="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return true
}

// A slow line is never told as a check that took too long: the limit of a check
// at a worker begins when its files are there, and then it holds.
func TestLimitBeginsAfterTheFiles(t *testing.T) {
	if Apart(t) {
		return
	}
	dir := t.TempDir()
	m := Merger{Dir: dir, Pool: dir, SDK: filepath.Join(dir, "sdk"), Modules: filepath.Join(dir, "modules")}
	// ask gives the worker a minute more than the limit, to say itself that it was late.
	j := job{files: filepath.Join(dir, "sent", "files"), limit: time.Second - time.Minute}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(j.files, 0700))
	for path, data := range map[string][]byte{
		m.SDK: nil, m.Modules: nil,
		m.worker(0):                    []byte("worker: machine /job /kept\n"),
		filepath.Join(j.files, "file"): make([]byte, 1<<20), // more than a pipe holds
	} {
		must(os.WriteFile(path, data, 0600))
	}
	log, err := os.Create(filepath.Join(dir, "output"))
	must(err)
	defer log.Close()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ask := func(ssh string) int {
		must(os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+ssh+"\n"), 0700))
		status, err := m.ask(0, "ask", j, log)
		must(err)
		return status
	}
	if status := ask("echo; sleep 3; cat >/dev/null; exit 41"); status != passed {
		t.Error("a transfer longer than the limit ended the check:", status)
	}
	began := time.Now()
	if status := ask("echo; cat >/dev/null; exec sleep 30"); status != 0 || time.Since(began) > 20*time.Second {
		t.Error("a command longer than the limit went on:", status, time.Since(began))
	}
}

// No merge brings a machine its files: it takes a check only when a first run
// with the same inputs has ended there, passed or failed. A worker that has too
// little room or is taken away costs no outcome, and without a border nothing of
// a closed command runs there.
func TestMachineIsReadyAfterItsFirstRun(t *testing.T) {
	if Apart(t) {
		return
	}
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m := Merger{Dir: dir, Pool: dir, SDK: filepath.Join(dir, "sdk"), Modules: filepath.Join(dir, "modules.tar.gz"), Path: os.Getenv("PATH"), Workers: []string{"any"}}
	j := job{files: filepath.Join(dir, "sent", "files"), home: filepath.Join(dir, "home"), inputs: filepath.Join(dir, "inputs"), limit: time.Minute}
	bin, kept := filepath.Join(dir, "bin"), filepath.Join(dir, "kept")
	for _, folder := range []string{j.files, j.inputs, bin, kept, filepath.Join(dir, "modules")} {
		must(os.MkdirAll(folder, 0700))
	}
	must(exec.Command("tar", "-czf", m.Modules, "-C", dir, "modules").Run())
	must(exec.Command("tar", "-czf", m.SDK, "-C", dir, "bin").Run())
	stand := map[string]string{"ssh": `while [ "$1" = -o ]; do shift 2; done; shift; exec "$@"`}
	// Free are as many GB as the file says.
	free := func(gb string) { must(os.WriteFile(filepath.Join(dir, "free"), []byte(gb), 0600)) }
	free("11")
	stand["df"] = `gb=$(cat '` + dir + `/free')
echo Filesystem 1024-blocks Used Available Capacity Mounted
for path in 1 2; do echo "/dev/x 1 1 $((gb * 1024 * 1024)) 1% /"; done`
	// The Mac does not have these two.
	for name, text := range map[string]string{"flock": "exit 0", "setsid": `exec perl -e 'setpgrp; exec @ARGV' "$@"`} {
		if _, err := exec.LookPath(name); err != nil {
			stand[name] = text
		}
	}
	for name, text := range stand {
		must(os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+text+"\n"), 0700))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	worker := func(name string) (end func() error) {
		at := filepath.Join(dir, name)
		must(os.MkdirAll(filepath.Join(at, "work"), 0700))
		must(os.WriteFile(filepath.Join(at, "work", "worker.sh"), []byte(script), 0600))
		cmd := exec.Command("bash", filepath.Join(at, "work", "worker.sh"), "work")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ended alone, what it has just called still writes in the folder.
		cmd.Env = append(os.Environ(), "OFFLOAD_JOB_DIR="+at, "OFFLOAD_MACHINE=machine", "BASE="+kept)
		must(cmd.Start())
		for began := time.Now(); ; time.Sleep(50 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(at, "request")); err == nil {
				break
			} else if time.Since(began) > 10*time.Second {
				t.Fatal("no worker", err)
			}
		}
		must(os.WriteFile(m.worker(0), []byte("worker: machine "+at+" "+kept+"\n"), 0600))
		// It says nil if the worker had ended by itself.
		return func() error { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); return cmd.Wait() }
	}
	input := func(text string) {
		j.Inputs = []string{"input"}
		path := filepath.Join(j.inputs, "input")
		must(os.WriteFile(path, []byte(text), 0600))
		sum, err := digest(path)
		must(err)
		j.sums = []string{sum}
	}
	check := func(when, on, run string, status, place int) {
		t.Helper()
		j.On, j.Run = on, run
		output := filepath.Join(dir, "output")
		if s, p, err := m.runCheck(j, output, nowhere); err != nil || s != status || p != place {
			t.Fatalf("%s: status %d in place %d, %v\n%s", when, s, p, err, tail(output))
		}
	}
	const machine, mac = 0, 1
	end := worker("one")
	defer func() { _ = end() }()
	input("b")
	check("before a first run", "", "true", passed, mac)
	check("its first run", "linux", "true", passed, machine)
	check("after its first run", "", "true", passed, machine)
	input("a")
	check("another input", "", "true", passed, mac)
	check("no other place", "linux", "exit 1", failed, machine)
	check("after a first run that failed", "", "true", passed, machine)
	// Protects: a command never fills the disk of a machine that others use. Below 10 GB the worker ends its own job, and
	// the next place does the check.
	once := filepath.Join(dir, "once")
	check("while the disk fills", "", "if mkdir '"+once+"'; then echo 7 >'"+filepath.Join(dir, "free")+"'; sleep 50; exit 1; fi", passed, mac)
	if err := end(); err != nil {
		t.Error("the worker did not end its job:", err)
	}
	free("11")
	end = worker("later")
	// Protects: a worker that is taken away during a command costs no outcome.
	must(os.RemoveAll(once))
	gone := make(chan bool)
	go func() {
		defer close(gone)
		for _, err := os.Stat(once); err != nil; _, err = os.Stat(once) {
			time.Sleep(50 * time.Millisecond)
		}
		_ = end()
	}()
	check("taken away", "", "if mkdir '"+once+"'; then sleep 20; exit 1; fi", passed, mac)
	<-gone
	end = worker("three")
	// Without a border nothing of a closed command runs at a worker, and the machine is not ready for one.
	j.Run, j.closed = "touch "+filepath.Join(dir, "ran"), "closed"
	for _, c := range []struct {
		bwrap, word string
		status      int
	}{{"exit 1", "first", 0}, {`while [ "$1" != --chdir ]; do shift; done; shift 2; exec "$@"`, "first", passed}, {"exit 1", "ask", 0}} {
		_ = os.Remove(filepath.Join(dir, "ran"))
		must(os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\n"+c.bwrap+"\n"), 0700))
		log, err := os.Create(filepath.Join(dir, "output"))
		must(err)
		status, err := m.ask(machine, c.word, j, log)
		log.Close()
		_, ran := os.Stat(filepath.Join(dir, "ran"))
		if err != nil || status != c.status || (ran == nil) != (status == passed) {
			t.Fatalf("closed, bwrap %q: status %d, %v, ran: %v\n%s", c.bwrap, status, err, ran == nil, tail(log.Name()))
		}
	}
}

// Protects: the key figures do not count a submission against its ticket if its
// checks only took too long, and do count it if one of them failed.
func TestUnjudged(t *testing.T) {
	check := func(status int) work.FailedCheck {
		file := filepath.Join(t.TempDir(), "log")
		log, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		defer log.Close()
		if _, err = (job{limit: time.Minute}).ended(log, status, "srv1"); err != nil {
			t.Fatal(err)
		}
		return work.FailedCheck{Last: tail(file)}
	}
	for _, c := range []struct {
		answer work.MergeAnswer
		want   bool
	}{
		{work.MergeAnswer{Outcome: work.NotMerged, Failed: []work.FailedCheck{check(late), check(late)}}, true},
		{work.MergeAnswer{Outcome: work.NotMerged, Failed: []work.FailedCheck{check(late), check(failed)}}, false},
		{work.MergeAnswer{Outcome: work.NotMerged, Conflicts: []string{"a"}}, false},
		{work.MergeAnswer{Outcome: work.Merged}, false},
	} {
		if Unjudged(c.answer) != c.want {
			t.Errorf("%+v: want %v", c.answer, c.want)
		}
	}
}
