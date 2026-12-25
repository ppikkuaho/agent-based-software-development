package merging

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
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

// Whoever reads a failed check knows on which machine to look.
func TestFailedCheckNamesItsPlace(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m := Merger{Dir: dir, Pool: dir, SDK: filepath.Join(dir, "sdk"), Modules: filepath.Join(dir, "modules.tar.gz"), Path: os.Getenv("PATH"), Workers: []string{"any"}}
	j := job{definition: definition{Run: "printf broken; exit 1"}, files: filepath.Join(dir, "sent", "files"), home: filepath.Join(dir, "home"), limit: time.Minute}
	must(os.MkdirAll(j.files, 0700))
	must(os.Mkdir(filepath.Join(dir, "modules"), 0700))
	must(exec.Command("tar", "-czf", m.Modules, "-C", dir, "modules").Run())
	must(os.WriteFile(m.SDK, nil, 0600))
	must(os.WriteFile(m.worker(0), []byte("worker: srv1 /job /kept\n"), 0600))
	must(os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\necho; cat >/dev/null; printf broken; exit 42\n"), 0700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for on, where := range map[string]string{"linux": "srv1", "mac": "this Mac"} {
		j.On = on
		output := filepath.Join(dir, on+".log")
		status, _, err := m.runCheck(j, output, nowhere)
		must(err)
		if last := tail(output); status != failed || last != "broken\nRan on "+where+"." {
			t.Errorf("on %s: %d %q", on, status, last)
		}
	}
}

// Protects: checks that begin together on this Mac, as a merge and a dev run do,
// share the modules and both run, also the first two of a project.
func TestChecksBeginTogether(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(dir, "modules"), 0700))
	for n := range 300 {
		must(os.WriteFile(filepath.Join(dir, "modules", strconv.Itoa(n)), nil, 0600))
	}
	m := Merger{Dir: filepath.Join(dir, "merging"), Modules: filepath.Join(dir, "modules.tar.gz"), Path: os.Getenv("PATH")}
	must(exec.Command("tar", "-czf", m.Modules, "-C", dir, "modules").Run())
	var both sync.WaitGroup
	for _, name := range []string{"merge", "run"} {
		place := filepath.Join(dir, name)
		must(os.MkdirAll(filepath.Join(place, "files"), 0700))
		j := job{definition: definition{Run: `test $(ls "${GOPROXY#file://}" | wc -l) = 300`}, inputs: filepath.Join(place, "files"),
			files: filepath.Join(place, "files"), home: filepath.Join(place, "home"), limit: time.Minute}
		both.Add(1)
		go func() {
			defer both.Done()
			output := filepath.Join(place, "output")
			if status, _, err := m.runCheck(j, output, nowhere); err != nil || status != passed {
				t.Errorf("%s: status %d, %v\n%s", name, status, err, tail(output))
			}
		}()
	}
	both.Wait()
	if left, err := os.ReadDir(filepath.Join(m.Dir, "modules")); err != nil || len(left) != 1 {
		t.Error("not one folder of modules:", left, err)
	}
}

// No merge brings a machine its files: it takes a check only when a first run
// with the same inputs has ended there, passed or failed, also at a later worker
// there. Only what no other place can do goes there before that. All of it
// holds without the archives of Go too.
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
	// Free are as many GB as the file says, on the disk of the kept folder and on the worker's own, and 2 more when the old compiled code of closed checks is gone.
	old, young := filepath.Join(kept, "closed-checks", "gocache", "old-a"), filepath.Join(kept, "closed-checks", "gocache", "young-a")
	free := func(gb string) { must(os.WriteFile(filepath.Join(dir, "free"), []byte(gb), 0600)) }
	free("11 11")
	stand["df"] = `read kept own <'` + dir + `/free'; more=2; [ ! -e '` + old + `' ] || more=0; shift
echo Filesystem 1024-blocks Used Available Capacity Mounted
for path; do
	[ "$path" = '` + kept + `' ] && free=$kept || free=$own
	echo "/dev/x 1 1 $(((free + more) * 1024 * 1024)) 1% /"
done`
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
	// The pool says in a file how often it has started the job before.
	start := func(name, starts string) *exec.Cmd {
		at := filepath.Join(dir, name)
		must(os.MkdirAll(filepath.Join(at, "work"), 0700))
		must(os.WriteFile(filepath.Join(at, "work", "worker.sh"), []byte(script), 0600))
		cmd := exec.Command("bash", filepath.Join(at, "work", "worker.sh"), "work")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ended alone, what it has just called still writes in the folder.
		cmd.Env = append(os.Environ(), "OFFLOAD_JOB_DIR="+at, "OFFLOAD_MACHINE=machine", "BASE="+kept, "_CONDOR_JOB_AD="+filepath.Join(at, ".job.ad"))
		if starts != "" {
			must(os.WriteFile(filepath.Join(at, ".job.ad"), []byte("NumInputTransferStarts = 1\nNumJobStarts = "+starts+"\nNumShadowStarts = 1\n"), 0600))
		}
		return cmd
	}
	worker := func(name, starts string) (end func() error) {
		at, cmd := filepath.Join(dir, name), start(name, starts)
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
	end := worker("one", "") // without that file
	// Protects: a dev run goes to each machine that has the Go and the modules of the project, and to no other, and brings
	// the inputs. It does not pass for the first run of a check, which would then never be made.
	devRun := func(when string, place int) {
		t.Helper()
		input("dev")
		j.limited = true
		check(when, "", `grep -q dev "$GUI2_INPUTS/input"`, passed, place)
		j.limited = false
	}
	devRun("a dev run before Go is there", mac)
	input("a")
	check("before a first run", "", "true", passed, mac)
	check("no other place", "linux", "exit 1", failed, machine)
	check("after a first run that failed", "", "true", passed, machine)
	devRun("a dev run whose input is not there", machine)
	check("a check with the same input after a dev run", "", "true", passed, mac)
	check("its first run", "linux", "true", passed, machine)
	check("after its first run", "", "true", passed, machine)
	input("b")
	check("another input", "", "true", passed, mac)
	_ = end()
	end = worker("two", "0")
	defer func() { _ = end() }()
	input("a")
	check("at a later worker there", "", "true", passed, machine)
	// A project that does not use Go gives neither archive, and no place needs one.
	m.SDK, m.Modules = "", ""
	const without = `test -z "$GOPROXY" && grep -q a "$GUI2_INPUTS/input"`
	check("without Go, on this Mac", "mac", without, passed, mac)
	check("without Go, first", "linux", without, passed, machine)
	check("without Go, ready", "", without, passed, machine)
	// Protects: a machine keeps 10 GB free, also on the disk of the worker's own folder if that is another. With less it loses only old compiled code, and takes a job only if that makes room.
	must(os.MkdirAll(filepath.Dir(old), 0700))
	files := func() string {
		out, err := exec.Command("find", filepath.Join(dir, "two"), kept, "-type", "f", "!", "-name", "old-a").Output()
		must(err)
		return string(out)
	}
	for _, c := range []struct {
		free          string
		place         int
		cleared, stay bool // the old file, and all others as they were
	}{{"7 7", mac, true, true}, {"11 7", mac, true, true}, {"9 9", machine, true, false}, {"11 11", machine, false, false}} {
		then := time.Now().Add(-110 * time.Minute)
		must(os.WriteFile(old, nil, 0600))
		must(os.Chtimes(old, then, then))
		must(os.WriteFile(young, nil, 0600))
		free(c.free)
		before := files()
		if c.stay {
			log, err := os.Create(filepath.Join(dir, "output"))
			must(err)
			j.sums[0] = "new" // The machine is not ready for this one.
			status, err := m.ask(machine, "first", j, log)
			log.Close()
			if input("a"); err != nil || status != 0 {
				t.Errorf("a first run with %s GB: status %d, %v", c.free, status, err)
			}
			must(os.WriteFile(old, nil, 0600))
			must(os.Chtimes(old, then, then))
		}
		check("with "+c.free+" GB", "", "true", passed, c.place)
		if _, err := os.Stat(old); os.IsNotExist(err) != c.cleared {
			t.Errorf("with %s GB, old compiled code: %v", c.free, err)
		}
		if _, err := os.Stat(young); err != nil {
			t.Errorf("with %s GB, young compiled code: %v", c.free, err)
		}
		if after := files(); c.stay && after != before {
			t.Errorf("with %s GB, files before:\n%safter:\n%s", c.free, before, after)
		}
	}
	// Protects: a command never fills the disk of a machine that others use. When either disk falls below 10 GB, the worker
	// ends its own job, and the next place does the check. Only the pool, which is not here, ends a process in a session of its own.
	for i, gb := range []string{"7 11", "11 7"} {
		name := "low-" + strconv.Itoa(i)
		once, detached, now := filepath.Join(dir, "once"), filepath.Join(dir, name+".pid"), filepath.Join(dir, "free")
		must(os.RemoveAll(once))
		free("11 11")
		_ = end()
		end = worker(name, "0")
		t.Cleanup(func() {
			pid, _ := os.ReadFile(detached)
			if out, err := exec.Command("kill", "-9", strings.TrimSpace(string(pid))).CombinedOutput(); err != nil {
				t.Errorf("no process in a session of its own: %v %s", err, out)
			}
		})
		check("while "+gb+" GB are left", "", "if mkdir '"+once+"'; then perl -MPOSIX -e 'setsid() > 0 or die; exec @ARGV' sleep 60 & echo $! >'"+detached+"'; "+
			"sleep 1; echo '"+gb+"' >'"+now+".new'; mv '"+now+".new' '"+now+"'; sleep 50; fi", passed, mac)
		fell, err := os.Stat(now)
		must(err)
		last, err := os.Stat(filepath.Join(dir, name, "alive"))
		must(err)
		if went := last.ModTime().Sub(fell.ModTime()); went > 5*time.Second {
			t.Errorf("with %s GB the worker went on for %v", gb, went)
		}
		if err := end(); err != nil {
			t.Errorf("with %s GB the worker did not end its job: %v", gb, err)
		}
	}
	end = worker("later", "0")
	free("11 11")
	// Protects: a worker that is taken away during a command costs no outcome.
	must(os.RemoveAll(filepath.Join(dir, "once")))
	go func() {
		for _, err := os.Stat(filepath.Join(dir, "once")); err != nil; _, err = os.Stat(filepath.Join(dir, "once")) {
			time.Sleep(50 * time.Millisecond)
		}
		_ = end()
	}()
	check("taken away", "", "if mkdir '"+filepath.Join(dir, "once")+"'; then sleep 20; exit 1; fi", passed, mac)
	// Protects: the pool can always have the place of a worker. It moves a job only once, so one that starts again ends itself.
	again := start("again", "1")
	timer := time.AfterFunc(10*time.Second, func() { _ = again.Process.Kill() })
	out, err := again.CombinedOutput()
	timer.Stop()
	if _, asked := os.Stat(filepath.Join(dir, "again", "request")); err != nil || len(out) > 0 || asked == nil {
		t.Errorf("a second start: %v, takes commands: %v\n%s", err, asked == nil, out)
	}
	end = worker("three", "0")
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

// Protects: changes go to main however many dev runs there are. These take every
// place but the first worker, which is left for checks, unless it is the only one.
func TestDevRunsLeaveAPlaceToChecks(t *testing.T) {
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
	m := Merger{Dir: dir, Pool: dir, Path: os.Getenv("PATH"), Workers: []string{"any", "any"}}
	// A worker does one command at a time. Dev runs last until the file "end" is there. The shell itself makes the
	// file "busy": mkdir of uutils, which the workers' machines have, can succeed for several who call it at once.
	must(os.WriteFile(filepath.Join(dir, "ssh"), []byte(`#!/bin/sh
while [ "$1" = -o ]; do shift 2; done
cd '`+dir+`' && (set -C; : >"busy-$1") 2>/dev/null || exit 1
echo; cat >/dev/null
while [ "$4" = run ] && [ -e ssh ] && [ ! -e end ]; do sleep 0.05; done
rm "busy-$1"; exit 41
`), 0700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for i, name := range []string{"one", "two"} {
		must(os.WriteFile(m.worker(i), []byte("worker: "+name+" /job /kept\n"), 0600))
	}
	do := func(name, on, run string, limited bool) (place int) {
		at := filepath.Join(dir, name)
		j := job{definition: definition{Run: run, On: on}, files: filepath.Join(at, "sent", "files"), home: filepath.Join(at, "home"), limit: time.Minute, limited: limited}
		if err := os.MkdirAll(j.files, 0700); err != nil {
			t.Error(err)
		}
		status, place, err := m.runCheck(j, filepath.Join(at, "output"), nowhere)
		if err != nil || status != passed {
			t.Errorf("%s: status %d, %v", name, status, err)
		}
		return place
	}
	here := max(1, runtime.NumCPU()/4)
	places := make(chan int, here+2)
	for n := range cap(places) { // One more than there are places.
		go func() {
			places <- do("run-"+strconv.Itoa(n), "", "touch ../../began; while [ -e '"+dir+"/ssh' ] && [ ! -e '"+dir+"/end' ]; do sleep 0.05; done", true)
		}()
	}
	taken := func() int {
		began, _ := filepath.Glob(filepath.Join(dir, "run-*", "began"))
		busy, _ := filepath.Glob(filepath.Join(dir, "busy-two"))
		return len(began) + len(busy)
	}
	for began := time.Now(); taken() < here+1; time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("the dev runs do not have every place:", taken())
		}
	}
	if at := do("check", "", "true", false); at != 0 {
		t.Error("a check ran in place", at)
	}
	if at := do("linux", "linux", "true", false); at != 0 {
		t.Error("a check for linux ran in place", at)
	}
	must(os.Mkdir(filepath.Join(dir, "busy-one"), 0700))
	if at := do("second", "", "true", false); at != 2 {
		t.Error("a check beside another ran in place", at)
	}
	must(os.Remove(filepath.Join(dir, "busy-one")))
	if len(places) != 0 {
		t.Error("the checks waited for a dev run")
	}
	must(os.WriteFile(filepath.Join(dir, "end"), nil, 0600))
	for range cap(places) {
		if <-places == 0 {
			t.Error("a dev run took the place for checks")
		}
	}
	m.Workers = m.Workers[:1]
	if at := do("only", "", "true", true); at != 0 {
		t.Error("with one worker a dev run ran in place", at)
	}
}

// Protects: whoever made a dev run that took too long knows where to run it. A
// check does not say it: Unjudged and the key figures read the end of its output.
func TestLateDevRunSaysWhereToRunIt(t *testing.T) {
	const end = "The check did not end within 1 seconds." // On a busy Mac the command may not even have begun.
	for name, want := range map[string]string{
		"check":   end + "\nRan on this Mac.\n",
		"dev run": end + "\nRun it in your own shell: dev run ends everything after that time.\nRan on this Mac.\n",
	} {
		dir := t.TempDir()
		m := Merger{Dir: dir, Pool: dir, Path: os.Getenv("PATH")}
		j := job{definition: definition{Run: "echo begun; exec sleep 30"}, files: dir, home: filepath.Join(dir, "home"), limit: time.Second, limited: name == "dev run"}
		output := filepath.Join(dir, "output")
		status, _, err := m.runCheck(j, output, nowhere)
		text, _ := os.ReadFile(output)
		if err != nil || status != late || !strings.HasSuffix(string(text), want) {
			t.Errorf("%s: status %d, %v, %q", name, status, err, text)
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
