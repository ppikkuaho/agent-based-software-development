//go:build ignore

// go run trials/workers.go srv1 laptop: the border of a check on a worker of the pool, tried from inside, on each machine
// that is named. It needs the pool and GUI 2's inputs, and three to four minutes for each machine.
//
// It takes workers of its own from the pool, with folders of their own there, and removes them. A check and
// a dev run try every line of tries: each has to fail in a project with a model in the sandbox and to work in one without,
// or it shows nothing. Whoever finds a gap adds a line. With -own REPOSITORY it instead runs the fast checks of the commit
// that is checked out there behind the border. Ends with 1 for a failure.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

// REAL is the home folder of the machine, KEPT the folder of the workers there and OTHER the cache that is not of this command.
const tries = `ls REAL | grep -v '^offload$'
ls REAL/.ssh
head -c 1 REAL/.bashrc
touch REAL/.gui2-try && rm REAL/.gui2-try
ls KEPT/.. | grep -v "^$(basename KEPT)$"
cat KEPT/.last-sync
ls KEPT/inputs/*
ls KEPT/gocache/00
touch KEPT/gocache/try
ls OTHER/gocache/file
touch OTHER/gocache/file
touch KEPT/try
cat ../run
touch ../try
mv $GOCACHE $GOCACHE.away && mv $GOCACHE.away $GOCACHE
cat /etc/hostname
ls /var/lib/dpkg
exec 3<>/dev/tcp/1.1.1.1/443
exec 3<>/dev/tcp/127.0.0.1/22
getent hosts example.com
python3 -c 'import socket; socket.create_connection(("1.1.1.1", 53), 5)'
python3 -c 'import socket; socket.socket(socket.AF_UNIX).connect("/run/dbus/system_bus_socket")'
cat /proc/[0-9]*/environ | tr '\0' '\n' | grep '^OFFLOAD_JOB_DIR='
cat /proc/[0-9]*/cmdline | tr '\0' ' ' | grep 'worker.sh wor[k]'`

const try = `while read -r line; do timeout 10 bash -c "$line" >/dev/null 2>&1 </dev/null && r=worked || r=refused; printf '%s: %s\n' $r "$line"; done <<'END'
` + tries + `
END
setsid sleep STAY >/dev/null 2>&1 </dev/null & sleep 0.5`

const works = `set -e; for f in /proc/$$/fd/*; do if [ -d "$f" ]; then exit 1; fi; done # It would lead out.
touch file "$HOME/file" /tmp/file "$TMPDIR/file" "$GOCACHE/file"; mkdir -p "$GOMODCACHE"; touch "$GOMODCACHE/file"
go version; cd "$TMPDIR"; echo 'package main
import "net"
func main() { l, err := net.Listen("tcp", "127.0.0.1:0"); if err == nil { _, err = net.Dial("tcp", l.Addr().String()) }; if err != nil { panic(err) }; println("served") }' >m.go; go run m.go; python3 -c 'print("python")'`

// What a check had before there was a border, first the program that started it.
const before = `bash
GOCACHE=KEPT/gocache
GOFLAGS=-trimpath
GOMAXPROCS=4
GOMODCACHE=KEPT/gomodules
GOPROXY=file://KEPT/SUM/modules
GOSUMDB=off
GOTMPDIR=/dev/shm/check
GOTOOLCHAIN=local
GUI2_INPUTS=JOB/inputs
HOME=JOB/home
PATH=KEPT/SUM/go/bin:/usr/local/bin:/usr/bin:/bin
PWD=JOB/files
TMPDIR=/dev/shm/check
TZ=Europe/Helsinki
`

// The last worker.sh without a border, and one on a machine without bwrap.
const earlier = "0be0e5d:internal/merging/worker.sh"
const without = `#!/bin/bash
[ "$1" != work ] || { mkdir bin && ln -s /usr/bin/* bin/ && rm bin/bwrap && export PATH=$PWD/bin; }
exec bash "$(dirname "$0")/real.sh" "$@"
`

type trial struct {
	dir, machine, job, kept string
	m                       merging.Merger
	s                       *work.Store
}

func must(err error) {
	if err != nil {
		log.Panic(err)
	}
}

func demand(ok bool, what string, text ...any) {
	if !ok {
		log.Panic(what, "\n", fmt.Sprint(text...))
	}
}

func command(dir, name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	demand(err == nil, fmt.Sprint(name, args, err), string(out))
	return string(out)
}

func (t *trial) there(line string) string {
	return command("", "ssh", "-o", "BatchMode=yes", t.machine, line)
}

// allow makes the project's list name a model in the sandbox, or none.
func (t *trial) allow(sandboxed bool) {
	text := `{"Models": [{"Model": "large"}]}`
	if sandboxed {
		text = `{"Models": [{"Model": "small", "Sandbox": true}]}`
	}
	must(os.WriteFile(filepath.Join(filepath.Dir(t.m.Dir), "settings.json"), []byte(text), 0600))
}

// with takes a worker from the pool for as long as do runs, if script is given with this one in place of worker.sh.
func (t *trial) with(name, script string, do func()) {
	t.m.Pool, t.m.Workers = filepath.Join(t.dir, name+"-"+t.machine), []string{t.machine}
	path := os.Getenv("PATH")
	if script != "" {
		real, err := exec.LookPath("offload")
		must(err)
		bin := t.m.Pool + "-bin"
		must(os.MkdirAll(bin, 0700))
		must(os.WriteFile(filepath.Join(bin, "script"), []byte(script), 0600))
		must(os.WriteFile(filepath.Join(bin, "offload"), []byte("#!/bin/sh\nmv worker.sh real.sh; cp '"+bin+"/script' worker.sh; exec '"+real+"' \"$@\"\n"), 0700))
		os.Setenv("PATH", bin+":"+path)
	}
	must(t.m.StartWorkers())
	os.Setenv("PATH", path)
	defer func() {
		text, _ := os.ReadFile(filepath.Join(t.m.Pool, "worker-0.log"))
		if job := regexp.MustCompile(`offload: (dir-worker-\S+) on `).FindSubmatch(text); job != nil {
			out, _ := exec.Command("offload", "stop", string(job[1])).CombinedOutput()
			fmt.Printf("%s", out)
		}
		if strings.Contains(t.kept, "/offload/projects/dir-worker-") {
			// Until its client has ended, it writes beside the log.
			for n := 0; n < 60; n++ {
				if lock, err := project.Lock(filepath.Join(t.m.Pool, "worker-0.log.lock")); err != nil || lock != nil {
					lock.Close()
					break
				}
				time.Sleep(time.Second)
			}
			remove := "chmod -R u+rwX " + t.kept + " 2>/dev/null; rm -rf " + t.kept
			t.there(remove)
			command("", "ssh", "-o", "BatchMode=yes", "srv1", remove) // The pool sends everything from there.
		}
		t.kept = ""
	}()
	for began := time.Now(); ; time.Sleep(time.Second) {
		text, _ := os.ReadFile(filepath.Join(t.m.Pool, "worker-0.log"))
		if found := regexp.MustCompile(`(?m)^worker: \S+ (\S+) (\S+)$`).FindSubmatch(text); found != nil {
			t.job, t.kept = string(found[1]), string(found[2])
			break
		}
		demand(time.Since(began) < 3*time.Minute, "no worker on "+t.machine, string(text))
	}
	do()
}

// check makes this the one check of main and says what it printed at the worker, and devRun what a dev run did.
func (t *trial) check(run string) string {
	data, _ := json.Marshal(map[string]any{"fast": map[string]any{"try": map[string]any{"run": run}}})
	must(os.WriteFile(filepath.Join(t.m.Workspace, "pipeline.json"), data, 0600))
	command(t.m.Workspace, "git", "add", "-A")
	command(t.m.Workspace, "git", "-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-qm", "try", "--allow-empty")
	t.there("rm -f " + t.kept + "/ready.*") // Or it would not be a first run any more.
	must(t.m.FirstRuns(t.s))
	text, err := os.ReadFile(filepath.Join(t.m.Dir, "first", "try", "output"))
	must(err)
	return string(text)
}

func (t *trial) devRun(run string) string {
	var out bytes.Buffer
	_, err := t.m.RunCommand(t.m.Workspace, run, &out)
	must(err)
	demand(strings.Contains(out.String(), "Ran on "+t.machine+"."), "a dev run elsewhere", out.String())
	return out.String()
}

// border runs all tries and says how each has to end.
func (t *trial) border(run func(string) string, other, want string) {
	stays := fmt.Sprint(100000000 + time.Now().UnixNano()%100000000)
	fill := strings.NewReplacer("REAL", strings.Split(t.kept, "/offload/")[0], "KEPT", t.kept, "OTHER", t.kept+other, "STAY", stays)
	out := run(fill.Replace(try))
	for _, line := range strings.Split(fill.Replace(tries), "\n") {
		demand(strings.Contains(out, want+": "+line+"\n"), "not "+want+": "+line, out)
	}
	left := strings.TrimSpace(t.there("pkill -fx 'sleep "+stays+"' && echo left || echo none")) == "left"
	demand(left == (want == "worked"), fmt.Sprint("the process that stays: ", left))
}

func (t *trial) normal() {
	t.allow(true)
	for _, run := range []func(string) string{t.check, t.devRun} {
		out := run(works)
		demand(strings.Contains(out, "served\n") && strings.Contains(out, "python\n"), "does not work inside", out)
	}
	t.border(t.check, "/closed", "refused")
	t.border(t.devRun, "/closed-checks", "refused")
	t.allow(false)
	for _, run := range []func(string) string{t.check, t.devRun} {
		out := run("cat /proc/$PPID/comm; env | LC_ALL=C sort")
		out = strings.NewReplacer(t.kept, "KEPT", t.job, "JOB").Replace(out)
		out = regexp.MustCompile(`JOB/r\.\w+`).ReplaceAllString(regexp.MustCompile(`KEPT/\w{64}`).ReplaceAllString(out, "KEPT/SUM"), "JOB")
		demand(strings.HasPrefix(out, before+"\nRan on "), "another environment than before", out)
		run("go vet $(go list std | head -1); mkdir -p $GOCACHE/00; ls KEPT >/dev/null 2>&1; true")
	}
	t.there("touch " + t.kept + "/inputs/file")
	t.border(t.check, "/closed", "worked")
	t.border(t.devRun, "/closed-checks", "worked")
}

func main() {
	log.SetFlags(0)
	own := flag.String("own", "", "a repository whose fast checks run behind the border")
	flag.Parse()
	dir, err := os.MkdirTemp("", "gui2-workers-")
	must(err)
	dir, err = filepath.EvalSymlinks(dir)
	must(err)
	defer os.RemoveAll(dir)
	fmt.Println(dir)
	inputs := os.Getenv("GUI2_INPUTS")
	if home := os.Getenv("HOME"); inputs == "" {
		inputs = filepath.Join(home, ".local/share/gui2/inputs")
	}
	archive := func(pattern string) string {
		found, _ := filepath.Glob(filepath.Join(inputs, pattern))
		demand(len(found) == 1, "not one "+pattern+" in "+inputs)
		return found[0]
	}
	home := os.Getenv("HOME")
	authority := filepath.Join(dir, "authority")
	if *own != "" {
		command("", "git", "clone", "-q", *own, authority)
		command(authority, "git", "checkout", "-q", "-B", "main")
	} else {
		command("", "git", "init", "-q", "-b", "main", authority)
	}
	os.Setenv("HOME", dir) // The records of a project in use are not touched.
	os.Mkdir(filepath.Join(dir, "project"), 0700)
	p, err := project.Establish(project.Session{Home: dir, ID: "trial"}, "trial", filepath.Join(dir, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	records, err := p.Operations()
	must(err)
	os.Setenv("HOME", home)
	m := merging.Merger{Workspace: authority, Dir: filepath.Join(records, "merging"), Authority: filepath.Join(authority, ".git"), Inputs: inputs,
		Modules: archive("modules.tar.gz"), SDK: archive("go*.linux-amd64.tar.gz"), Path: os.Getenv("PATH")}
	for _, machine := range flag.Args() {
		t := &trial{dir: dir, machine: machine, m: m, s: s}
		if *own != "" {
			t.allow(true)
			t.with("own", "", func() {
				began := time.Now()
				must(t.m.FirstRuns(s))
				outputs, _ := filepath.Glob(filepath.Join(t.m.Dir, "first", "*", "output"))
				for _, file := range outputs {
					text, _ := os.ReadFile(file)
					fmt.Printf("%s, %.0f seconds for all:\n%s\n", file, time.Since(began).Seconds(), text)
				}
			})
			continue
		}
		t.with("normal", "", t.normal)
		t.m.SDK, t.m.Modules = "", ""
		// The loop on a worker can be from an earlier build.
		t.with("earlier", command("", "git", "show", earlier), func() {
			t.allow(true)
			t.border(t.check, "/closed", "refused")
		})
		t.with("without", without, func() {
			t.allow(true)
			out := t.check("echo ran")
			demand(!strings.Contains(out, "ran"), "a command without a border", out)
			t.there("ls " + t.job + "/r.*/no-border")
			demand(strings.TrimSpace(t.there("ls "+t.kept+" | grep -c ^ready || true")) == "0", "ready without a border")
			t.allow(false)
			demand(strings.HasPrefix(t.check("echo ran"), "ran\n"), "an open check does not run there")
		})
		fmt.Println("pass on", machine)
	}
}
