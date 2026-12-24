package development

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary also stands in for the pool client and for a dev that can
// be killed, each as a process of its own.
func TestMain(m *testing.M) {
	switch os.Getenv("GUI2_TEST_AS") {
	case "offload":
		os.Exit(standIn(os.Args[1:]))
	case "dev":
		var a struct {
			C GoCheck
			W Workspace
			R []string
			F string
		}
		if err := json.Unmarshal([]byte(os.Args[1]), &a); err != nil {
			panic(err)
		}
		if a.F != "" {
			_, err := a.C.Follow(a.W.Root, a.F)
			fmt.Println(err)
			os.Exit(0)
		}
		_, err := a.C.Check(a.W, What{Command: &Command{Run: a.R}})
		fmt.Println(err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// standIn runs a job as offload does: in folders of its own, by a process
// that outlives the client, and delivered only to a client that waits.
// GUI2_TEST_POOL holds its jobs and a file "fault".
func standIn(args []string) int {
	syscall.CloseOnExec(3) // the client's lock is not the machine's
	pool := os.Getenv("GUI2_TEST_POOL")
	fault, _ := os.ReadFile(filepath.Join(pool, "fault"))
	job := func(id string) string { return filepath.Join(pool, "jobs", id) }
	// A test that failed or was killed leaves no process: each ends when the
	// test's folder or the test itself has gone.
	owner, _ := strconv.Atoi(os.Getenv("GUI2_TEST_OWNER"))
	abandoned := func(dir string) bool { return !exists(dir) || syscall.Kill(owner, 0) != nil }
	wait := func(id string) {
		for !exists(filepath.Join(job(id), "done")) {
			if abandoned(job(id)) {
				os.Exit(130)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	fetch := func(id, to string) {
		check(os.MkdirAll(filepath.Dir(to), 0700))
		check(exec.Command("cp", "-R", filepath.Join(job(id), "back"), to).Run())
		state := "exit 0"
		if !exists(filepath.Join(to, "exit")) {
			state = "removed"
		}
		fmt.Printf("offload: %s %s -> %s\n", id, state, to)
	}
	switch args[0] {
	case "job": // the machine
		dir := args[1]
		log, err := os.Create(filepath.Join(dir, "back", "job.log"))
		check(err)
		cmd := exec.Command(args[2], args[3:]...)
		cmd.Dir, cmd.Stdout, cmd.Stderr = filepath.Join(dir, "work"), log, log
		cmd.Env = append(os.Environ(), "OFFLOAD_JOB_DIR="+dir, "OFFLOAD_OUT="+filepath.Join(dir, "back", "out"), "OFFLOAD_CACHE="+filepath.Join(dir, "cache"),
			"OFFLOAD_INPUTS="+filepath.Join(dir, "inputs"), "OFFLOAD_JOB_ID="+filepath.Base(dir), "OFFLOAD_MACHINE=stand-in", "OFFLOAD_NCPUS=1")
		if string(fault) == "started again" {
			fmt.Fprintf(log, "gui2: command starts at %s\nfirst start: no space left on device\n", os.Getenv("GUI2_TEST_REVISION"))
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		check(cmd.Start())
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		for running := true; running; {
			select {
			case <-ended:
				running = false
			case <-time.After(20 * time.Millisecond):
				if stopped := exists(filepath.Join(dir, "stopped")); stopped || abandoned(dir) {
					syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
					<-ended
					if stopped {
						check(os.WriteFile(filepath.Join(dir, "done"), nil, 0600))
					}
					return 0
				}
			}
		}
		check(os.WriteFile(filepath.Join(dir, "back", "exit"), fmt.Appendln(nil, cmd.ProcessState.ExitCode()), 0600))
		if string(fault) == "end lost" {
			check(os.Remove(filepath.Join(dir, "back", "out", "command.exit")))
		}
		check(os.WriteFile(filepath.Join(dir, "done"), nil, 0600))
		return 0
	case "list":
		names, _ := filepath.Glob(job("dir-*"))
		for _, name := range names {
			fmt.Printf("%s\tany Linux host\tqueued\n", filepath.Base(name))
		}
		return 0
	case "status":
		if string(fault) == "lost" {
			fmt.Println(args[1], "absent (no folder)")
		} else {
			state, err := os.ReadFile(filepath.Join(pool, "state"))
			if err != nil {
				state = []byte("running")
			}
			fmt.Println(args[1], string(state))
		}
		return 0
	case "log":
		if string(fault) == "lost" {
			return 2
		}
		if len(args) > 2 {
			wait(args[1])
		}
		return 0
	case "fetch":
		if string(fault) == "delivery and fetch fail" {
			return 2
		}
		fetch(args[1], args[3])
		return 0
	case "free":
		return 0
	case "stop":
		check(os.WriteFile(filepath.Join(job(args[1]), "asked to stop"), nil, 0600))
		if !exists(filepath.Join(job(args[1]), "done")) {
			check(os.WriteFile(filepath.Join(job(args[1]), "stopped"), nil, 0600))
			wait(args[1])
		}
		return 0
	}
	if string(fault) == "refused" {
		fmt.Println("offload: no Linux host fits this job")
		return 2
	}
	stage, err := os.Getwd()
	check(err)
	id := "dir-" + filepath.Base(stage) + "-abcd-gui2-check-261224-010203-abcd"
	dir := job(id)
	for _, name := range []string{"work", "inputs", "cache", "back/out"} {
		check(os.MkdirAll(filepath.Join(dir, name), 0700))
	}
	check(exec.Command("cp", "inputs.sha256", filepath.Join(dir, "work")).Run())
	end := slices.Index(args, "--")
	for i := range end {
		if args[i] == "-i" {
			check(exec.Command("cp", args[i+1], filepath.Join(dir, "inputs")).Run())
		}
	}
	if string(fault) == "input changed" {
		check(os.WriteFile(filepath.Join(dir, "inputs", "data.bin"), []byte("other"), 0600))
	}
	meta, err := json.Marshal(map[string]any{"id": id, "repo": stage, "argv": args[end+1:]})
	check(err)
	check(os.WriteFile(filepath.Join(dir, "back", "meta.json"), meta, 0600))
	if string(fault) != "lost" {
		machine := exec.Command(os.Args[0], append([]string{"job", dir}, args[end+1:]...)...)
		machine.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		check(machine.Start())
	}
	if string(fault) != "reply lost" {
		fmt.Printf("offload: %s on any Linux host: 1 CPUs\n", id)
	}
	if string(fault) == "lost" || string(fault) == "reply lost" {
		return 130
	}
	wait(id)
	if args[0] == "mac" && strings.HasPrefix(string(fault), "delivery") {
		for !exists(filepath.Join(dir, "asked to stop")) && !abandoned(dir) {
			time.Sleep(10 * time.Millisecond)
		}
		if string(fault) != "delivery is slow" {
			return 130
		}
	}
	fetch(id, filepath.Join(stage, "offload-jobs", id))
	return 0
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

type fixture struct {
	GoCheck
	w    Workspace
	pool string
}

func (f fixture) fault(name string) {
	check(os.WriteFile(filepath.Join(f.pool, "fault"), []byte(name), 0600))
}

func (f fixture) jobs() int {
	names, _ := filepath.Glob(filepath.Join(f.pool, "jobs", "*"))
	return len(names)
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(err)
	f := fixture{pool: filepath.Join(root, "pool"), w: Workspace{Root: filepath.Join(root, "project")}}
	f.GoCheck = GoCheck{SDK: filepath.Join(root, "inputs", "go.tgz"), Modules: filepath.Join(root, "inputs", "modules.tgz"), Runs: filepath.Join(root, "runs")}
	for _, dir := range []string{f.pool, f.w.Root, filepath.Dir(f.SDK), filepath.Join(root, "bin")} {
		check(os.Mkdir(dir, 0700))
	}
	for path, name := range map[string]string{f.SDK: "go/bin/go", f.Modules: "modules/list"} {
		var data bytes.Buffer
		gz := gzip.NewWriter(&data)
		w := tar.NewWriter(gz)
		check(w.WriteHeader(&tar.Header{Name: name, Mode: 0700}))
		check(errors.Join(w.Close(), gz.Close(), os.WriteFile(path, data.Bytes(), 0600)))
	}
	check(os.WriteFile(filepath.Join(root, "inputs", "data.bin"), []byte("data"), 0600))
	self, err := os.Executable()
	check(err)
	script := "#!/bin/sh\nGUI2_TEST_AS=offload exec '" + self + "' \"$@\"\n"
	check(os.WriteFile(filepath.Join(root, "bin", "offload"), []byte(script), 0700))
	t.Setenv("PATH", filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	t.Setenv("GUI2_TEST_POOL", f.pool)
	t.Setenv("GUI2_TEST_OWNER", strconv.Itoa(os.Getpid()))
	// What git archive would leave out must reach the command.
	check(os.WriteFile(filepath.Join(f.w.Root, ".gitattributes"), []byte("secret export-ignore\n"), 0600))
	check(os.WriteFile(filepath.Join(f.w.Root, "secret"), []byte("committed\n"), 0600))
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t", "commit", "-qm", "first"},
		{"-c", "user.name=t", "-c", "user.email=t", "commit", "-qm", "second", "--allow-empty"}} {
		_, err = git(f.w.Root, args...)
		check(err)
	}
	f.w.Base, err = git(f.w.Root, "rev-parse", "HEAD")
	check(err)
	t.Setenv("GUI2_TEST_REVISION", f.w.Base)
	return f
}

// An agent acts on fail and only repeats on unavailable, so neither may stand
// for the other. The tests of the Go check cover its reading of Go's own
// output, not a status that any program can return, and none runs a script.
func TestCommandOutcomes(t *testing.T) {
	f := newFixture(t)
	sh := func(script string) []string { return []string{"sh", "-c", script} }
	for name, tc := range map[string]struct {
		fault   string
		run     []string
		outcome string
		exit    int // -1: none
		said    string
	}{
		"pass":          {"", sh(`test "$(git rev-parse HEAD)" = ` + f.w.Base + ` && test -z "$(git status --porcelain)" && cat secret && ls $OFFLOAD_INPUTS && test -z "$GUI2_TEST_POOL"`), "pass", 0, "committed data.bin"},
		"fail":          {"", sh("echo broken; exit 1"), "fail", 1, "broken"},
		"asks to retry": {"", sh("exit 75"), "fail", 75, ""},
		"not runnable":  {"", []string{"/"}, "fail", 126, ""},
		"not found":     {"", []string{"no-such-tool"}, "fail", 127, "no-such-tool: not found"},
		"no assignment": {"", []string{"A=1"}, "fail", 127, "not found"},
		"killed":        {"", sh("kill -9 $$"), "unavailable", 137, "killed"},
		"terminated":    {"", sh("kill -15 $$"), "unavailable", 143, "killed"},
		"full disk":     {"", sh("echo 'write: No space left on device'; exit 1"), "unavailable", 1, "full disk"},
		"only a word":   {"", sh("echo 'No space left on device'"), "pass", 0, ""},
		// The pool repeats a job that lacked memory. The first start is not the outcome.
		"started again": {"started again", sh("echo broken; exit 1"), "fail", 1, "broken"},
		"end lost":      {"end lost", sh("exit 0"), "unavailable", -1, "no receipt of its end"},
		"input changed": {"input changed", sh("exit 0"), "unavailable", -1, "changed on the way"},
		"refused":       {"refused", sh("exit 0"), "unavailable", -1, "no Linux host fits"},
	} {
		t.Run(name, func(t *testing.T) {
			f.fault(tc.fault)
			r, err := f.Check(f.w, What{Command: &Command{Inputs: []string{"data.bin", "data.bin"}, Run: tc.run}})
			exit := -1
			if r.Exit != nil {
				exit = *r.Exit
			}
			said := strings.Join(append(r.LastLines, r.Failures...), " ")
			if r.Outcome != tc.outcome || exit != tc.exit || !strings.Contains(said, tc.said) || (err != nil) != (tc.outcome == "unavailable") {
				t.Fatalf("%+v %v", r, err)
			}
			if saved, err := f.Result(r.Run); err != nil || saved.Outcome != tc.outcome {
				t.Fatal("not kept", saved, err)
			}
			if err = f.Passing(f.w.Root, r.Run, f.w.Base); err == nil {
				t.Fatal("a typed command counts for dev submit")
			}
		})
	}
	// Refused before a job is made.
	before := f.jobs()
	folder := filepath.Dir(f.SDK)
	check(os.Symlink(f.SDK, filepath.Join(folder, "link")))
	check(os.Mkdir(filepath.Join(folder, "folder"), 0700))
	for _, name := range []string{"link", "folder", "absent", "", "..", "../inputs/data.bin", filepath.Join(folder, "data.bin")} {
		if r, err := f.Check(f.w, What{Command: &Command{Inputs: []string{name}, Run: []string{"true"}}}); err == nil || r.Run != "" {
			t.Fatalf("sent %q: %+v", name, r)
		}
	}
	if f.jobs() != before {
		t.Fatal("a job was made")
	}
}

// Every way a shell can end must lead back to the one job. The tests of a
// fetched job start from files; none starts, kills or repeats a request.
func TestNothingIsStartedTwice(t *testing.T) {
	for _, tc := range []string{"dev killed", "dev and client killed", "reply lost", "lost"} {
		t.Run(tc, func(t *testing.T) {
			f := newFixture(t)
			gate := filepath.Join(f.pool, "go-on")
			run := []string{"sh", "-c", "while ! test -e " + gate + "; do sleep 0.05; done; echo finished"}
			if tc == "reply lost" || tc == "lost" {
				f.fault(tc)
				check(os.WriteFile(gate, nil, 0600))
				first, err := f.Check(f.w, What{Command: &Command{Run: run}})
				if tc == "reply lost" && (err != nil && !errors.Is(err, errUncollected) || first.Run == "") {
					t.Fatal(first, err)
				}
				r, err := f.Check(f.w, What{Command: &Command{Run: run}})
				want := map[string]string{"reply lost": "pass", "lost": "unavailable"}[tc]
				if r.Run != first.Run || r.Outcome != want || f.jobs() != 1 {
					t.Fatal(first, r, err, f.jobs())
				}
				return
			}
			arg, err := json.Marshal(map[string]any{"C": f.GoCheck, "W": f.w, "R": run})
			check(err)
			self, err := os.Executable()
			check(err)
			dev := exec.Command(self, string(arg))
			dev.Env = append(os.Environ(), "GUI2_TEST_AS=dev")
			dev.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			check(dev.Start())
			var again Result
			for deadline := time.Now().Add(20 * time.Second); f.jobs() == 0 || !strings.HasPrefix(again.State, "starting"); {
				if time.Now().After(deadline) {
					t.Fatal("never running", again)
				}
				time.Sleep(20 * time.Millisecond)
				if names, _ := filepath.Glob(filepath.Join(f.Runs, "run-*", "check-*")); len(names) == 1 {
					if again, err = f.Check(f.w, What{Command: &Command{Run: run}}); err == nil || again.Outcome != "unfinished" {
						t.Fatal("a followed check was repeated", again, err)
					}
				}
			}
			victim := dev.Process.Pid
			if tc != "dev killed" {
				victim = -victim
			}
			check(syscall.Kill(victim, syscall.SIGKILL))
			dev.Wait()
			go func() { time.Sleep(200 * time.Millisecond); os.WriteFile(gate, nil, 0600) }()
			r, err := f.Check(f.w, What{Command: &Command{Run: run}})
			if err != nil || r.Run != again.Run || r.Outcome != "pass" || !r.Recovered || f.jobs() != 1 {
				t.Fatal(r, err, f.jobs())
			}
			if r, err = f.Check(f.w, What{Command: &Command{Run: run}}); err != nil || r.Run == again.Run || f.jobs() != 2 {
				t.Fatal("an ended request was not run anew", r, err)
			}
		})
	}
}

// The parts of a set are found through the set alone.
func TestCutOffSetGoesOnWithItsJobs(t *testing.T) {
	f := newFixture(t)
	f.names(`{"one": {"run": ["true"]}, "two": {"run": ["true"]}}`)
	f.fault("reply lost")
	first, _ := f.Check(f.w, What{})
	r, err := f.Check(f.w, What{})
	if err != nil || r.Run != first.Run || r.Outcome != "pass" || f.jobs() != 2 {
		t.Fatal(first, r, err, f.jobs())
	}
}

// After a new build is put into use, or an input is replaced, a check left
// unfinished must neither hold up its commit nor pass for the check of today.
// Only a test that changes them between the two requests shows that.
func TestUnfinishedCheckOfAnOlderBuild(t *testing.T) {
	today := commandScript
	t.Cleanup(func() { commandScript = today })
	for _, changed := range []string{"definition", "input data.bin"} {
		t.Run(changed, func(t *testing.T) {
			f := newFixture(t)
			revision := f.names(`{"one": {"run": ["true"], "inputs": ["data.bin"]}}`)
			f.fault("reply lost")
			if changed == "definition" {
				commandScript = "# an earlier build\n" + today
			}
			first, err := f.Check(f.w, What{})
			if !errors.Is(err, errUncollected) {
				t.Fatal("not left unfinished", first, err)
			}
			commandScript = today
			if changed != "definition" {
				check(os.WriteFile(filepath.Join(filepath.Dir(f.SDK), "data.bin"), []byte("newer"), 0600))
			}
			f.fault("")
			old, err := f.Check(f.w, What{})
			if err != nil || old.Run != first.Run || old.Outcome != "pass" || f.jobs() != 1 {
				t.Fatal("not collected", old, err, f.jobs())
			}
			if err = f.Passing(f.w.Root, old.Run, revision); err == nil || !strings.Contains(err.Error(), "check "+changed+" changed since") {
				t.Fatal("it counts for today's check", err)
			}
			again, err := f.Check(f.w, What{})
			if err != nil || again.Run == old.Run {
				t.Fatal("not started anew", again, err)
			}
			check(f.Passing(f.w.Root, again.Run, revision))
		})
	}
}
