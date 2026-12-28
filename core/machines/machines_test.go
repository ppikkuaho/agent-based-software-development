package machines_test

import (
	"bufio"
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
	"testing"
	"time"

	"core/machines"
	"core/machines/internal/box"
	"core/machines/internal/places"
	"core/number"
	"core/storage"
)

// fixture is a project whose main has the file `old`, and Machines with one place
// for copies, on this machine.
type fixture struct {
	*testing.T
	home    string // everything lies in it, also what a run waits for
	project string
	store   *storage.Store
	door    machines.Door
	news    chan number.N
}

// No test hangs on what else the machine does that it runs on.
func init() {
	places.Beat = 50 * time.Millisecond
	places.Full = func(percent, ours, needs int) string { return "" }
}

// TestMain has df say that 100 GB are free: no test depends on the disk of the
// machine that it runs on. The program that a test starts and kills has it already.
func TestMain(m *testing.M) {
	if os.Getenv("MACHINES_TEST_HOME") != "" {
		os.Exit(m.Run())
	}
	os.Exit(func() int {
		tools, err := os.MkdirTemp("", "df")
		if err == nil {
			defer os.RemoveAll(tools)
			err = os.WriteFile(filepath.Join(tools, "df"), []byte("#!/bin/sh\necho /dev/x 1 1 104857600 1% /\n"), 0700)
		}
		if err != nil {
			panic(err)
		}
		os.Setenv("PATH", tools+":"+os.Getenv("PATH"))
		return m.Run()
	}())
}

func setUp(t *testing.T) *fixture {
	home, err := os.MkdirTemp("", "m") // A short name, because that of a socket has to be.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	f := &fixture{T: t, home: home, news: make(chan number.N, 100)}
	// The holders outlast the program. What they started has the folder in its command.
	t.Cleanup(func() { exec.Command("pkill", "-KILL", "-f", f.home).Run() })
	f.project = filepath.Join(f.home, "project.git")
	work := filepath.Join(f.home, "work")
	f.must(os.MkdirAll(filepath.Join(f.home, "machines"), 0700))
	f.must(os.WriteFile(filepath.Join(f.home, "machines/machines.json"), []byte(`{"here": {"places": 1, "processors": 2}}`), 0600))
	out, err := exec.Command("sh", "-ec", `git init -q -b main "$1"; cd "$1"; echo old > old; git add old
		git -c user.name=a -c user.email=a@localhost commit -qm first; git clone -q --bare . "$2"`, "sh", work, f.project).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return f
}

// main is the newest commit of the project, as Git prints it.
func (f *fixture) main() string {
	f.Helper()
	out, err := exec.Command("git", "--git-dir", f.project, "rev-parse", "main").Output()
	f.must(err)
	return string(out)
}

// commit gives one of the project with this project.json. Main stays without one.
func (f *fixture) commit(text string) string {
	f.Helper()
	out, err := exec.Command("sh", "-ec", `cd "$1/work"; git checkout -q --detach main; printf %s "$3" > project.json; git add project.json
		git -c user.name=a -c user.email=a@localhost commit -qm settings; git push -q "$2" HEAD:refs/heads/$(git rev-parse HEAD); git rev-parse HEAD`,
		"sh", f.home, f.project, text).CombinedOutput()
	if err != nil {
		f.Fatalf("%v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// killed runs the test as a program of its own in the same home, which says which runs it
// has begun, and kills it then.
func (f *fixture) killed() (runs []number.N) {
	f.Helper()
	program := exec.Command(os.Args[0], "-test.run=^"+f.Name()+"$")
	program.Env = append(os.Environ(), "MACHINES_TEST_HOME="+f.home)
	words, err := program.StdoutPipe()
	f.must(err)
	f.must(program.Start())
	said, _ := bufio.NewReader(words).ReadString('\n')
	program.Process.Kill()
	program.Wait()
	numbers, ok := strings.CutPrefix(said, "runs ")
	if !ok {
		f.Fatalf("the program said %q", said)
	}
	for _, word := range strings.Fields(numbers) {
		n, err := strconv.Atoi(word)
		f.must(err)
		runs = append(runs, number.N(n))
	}
	return runs
}

func (f *fixture) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

// start is the start of the program.
func (f *fixture) start() {
	var err error
	f.store, err = storage.Open(f.home)
	f.must(err)
	f.door = machines.New(f.store, machines.Projects{
		Names: func() []string { return []string{f.project} },
		Pages: func(string) string { return filepath.Join(f.home, "pages") },
		At:    func(string) (string, error) { return "", errors.New("away") },
	}, func(_ *storage.Act, n number.N) { f.news <- n })
	f.act(f.door.Start)
}

func (f *fixture) act(do func(a *storage.Act)) {
	f.store.Act(func(a *storage.Act) error { do(a); return nil })
}

func (f *fixture) run(command string, how machines.How) (n number.N) {
	f.act(func(a *storage.Act) { n = f.door.Run(a, f.door.Folder(a, f.project, "work", ""), command, how, 0) })
	return n
}

func (f *fixture) look(n number.N) (r machines.Report) {
	f.act(func(a *storage.Act) { r, _ = f.door.Look(a, n) })
	return r
}

// until waits for a report on n that is as wanted.
func (f *fixture) until(n number.N, what string, wanted func(r machines.Report) bool) machines.Report {
	f.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if r := f.look(n); wanted(r) {
			return r
		}
	}
	f.Fatalf("run %d is never %s: %+v", n, what, f.look(n))
	return machines.Report{}
}

func saysWaiting(r machines.Report) bool { return strings.HasSuffix(r.Output, "waiting\n") }

// ended waits until each of the runs is told of, and fails if one is told of twice.
func (f *fixture) ended(runs ...number.N) {
	f.Helper()
	open := map[number.N]bool{}
	for _, n := range runs {
		open[n] = true
	}
	for len(open) > 0 {
		select {
		case n := <-f.news:
			if !open[n] || f.look(n).Is == number.Open {
				f.Fatalf("told of %d, which has not just ended", n)
			}
			delete(open, n)
		case <-time.After(30 * time.Second):
			f.Fatalf("not told of the end of %v", open)
		}
	}
	select {
	case n := <-f.news:
		f.Fatalf("told of %d once more", n)
	case <-time.After(100 * time.Millisecond):
	}
}

// waiting is a command that says so and goes on once the test calls letGo.
func (f *fixture) waiting() string {
	return fmt.Sprintf("echo waiting; until [ -e %s/go ]; do sleep 0.02; done; echo done", f.home)
}

func (f *fixture) letGo() { f.must(os.WriteFile(filepath.Join(f.home, "go"), nil, 0600)) }

// Protects the builder's work: his test sees it as it is, and leaves it so.
func TestCopySeesTheFolderAndLeavesItAlone(t *testing.T) {
	t.Parallel()
	f := setUp(t)
	f.start()
	f.ended(f.run("echo new > new; echo changed > old", machines.InIt))
	onCopy := f.run("cat new old; echo x > written; echo x > old", machines.OnCopy)
	f.ended(onCopy)
	if r := f.look(onCopy); r.Is != number.Good || r.Output != "new\nchanged\n" {
		t.Errorf("the copy: %+v", r)
	}
	inIt := f.run("ls; cat old", machines.InIt)
	f.ended(inIt)
	if r := f.look(inIt); r.Output != "new\nold\nchanged\n" {
		t.Errorf("the folder afterwards: %+v", r)
	}

	// He works on while his test waits for the only place.
	before, waits := f.run(f.waiting(), machines.OnCopy), f.run("cat old", machines.OnCopy)
	waiting := f.until(waits, "waiting for a place", func(r machines.Report) bool { return r.Why == "waits for a place" })
	if waiting.Unsaved {
		t.Errorf("waiting without a saved copy: %+v", waiting)
	}
	f.ended(f.run("echo later > old", machines.InIt))
	f.letGo()
	f.ended(before, waits)
	if r := f.look(waits); r.Is != number.Good || r.Starts != 1 || r.Output != "changed\n" {
		t.Errorf("the copy that waited: %+v", r)
	}
}

// Protects main from Git in a folder, which would get past every check or take
// merged work off main, and an agent from code that is old without his knowing.
// What is his own stays as he left it.
func TestFolderFollowsMainAndNeverMovesIt(t *testing.T) {
	t.Parallel()
	f := setUp(t)
	f.start()
	begin := func(name, command string) (n number.N) {
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, f.project, name, ""), "export GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@localhost GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@localhost\n"+command, machines.InIt, 0)
		})
		return n
	}
	in := func(name, command string) string {
		t.Helper()
		n := begin(name, command)
		f.ended(n)
		return f.look(n).Output
	}
	main := f.main
	before := main()
	in("idle", "true")
	in("changed", "echo mine > old")
	own := in("committed", "git checkout -q main || git checkout -q -b main; echo mine > own; git add own; git commit -qm own; git push -q; git push -q origin HEAD:main; git push -q --all; git rev-parse HEAD")
	if main() != before {
		t.Error("an agent has moved main")
	}
	const look = "git rev-parse HEAD origin/main; cat old; git status --short"
	during := begin("during", f.waiting()+"; git fetch; "+look)
	f.until(during, "under way", saysWaiting)
	out, err := exec.Command("sh", "-ec", `cd "$1/work"; echo new > old; git -c user.name=a -c user.email=a@localhost commit -qam second
		git push -q "$2" main`, "sh", f.home, f.project).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f.letGo()
	f.ended(during)
	if got := f.look(during).Output; !strings.HasSuffix(got, "\n"+before+main()+"old\n") {
		t.Errorf("git fetch during a run: %q", got)
	}
	for name, want := range map[string]string{
		"idle":      main() + main() + "new\n",
		"changed":   before + main() + "mine\n M old\n",
		"committed": own[strings.LastIndex(strings.TrimSpace(own), "\n")+1:] + main() + "old\n",
	} {
		if got := in(name, look); got != want {
			t.Errorf("%s: %q, not %q", name, got, want)
		}
	}
}

// Protects: a turn or a check that nobody hears of.
func TestEndArrivesOnceAcrossARestart(t *testing.T) {
	if home := os.Getenv("MACHINES_TEST_HOME"); home != "" { // the program that ends
		f := &fixture{T: t, home: home, project: filepath.Join(home, "project.git"), news: make(chan number.N, 100)}
		f.start()
		turn, onCopy := f.run(f.waiting(), machines.InIt), f.run(f.waiting(), machines.OnCopy)
		f.until(turn, "under way", saysWaiting)
		f.until(onCopy, "under way", saysWaiting)
		fmt.Println("runs", turn, onCopy)
		select {}
	}
	t.Parallel()
	f := setUp(t)
	runs := f.killed()
	turn, onCopy := runs[0], runs[1]
	f.letGo()
	f.start()
	f.ended(turn, onCopy)
	for _, n := range []number.N{turn, onCopy} {
		if r := f.look(n); r.Is != number.Good || r.Starts != 1 || r.Output != "waiting\ndone\n" {
			t.Errorf("run %d: %+v", n, r)
		}
	}
}

// Protects a folder from two turns at once, and a copy that must start again
// from taking in work done since.
func TestHolderIsGone(t *testing.T) {
	t.Parallel()
	f := setUp(t)
	f.start()
	late := filepath.Join(f.home, "late")
	turn := f.run("echo $$; "+f.waiting()+"; echo $$ > "+late, machines.InIt)
	// A copy can outlive its holder. Keep the first out of the way until the
	// retry has finished cleaning up the same place.
	onCopy := f.run(`cat old; cd `+f.home+`
if mkdir first 2>/dev/null; then
    echo waiting; until [ -e leave ]; do sleep 0.02; done
else
    `+f.waiting()+`
fi`, machines.OnCopy)
	r := f.until(turn, "under way", saysWaiting)
	pid, err := strconv.Atoi(strings.Fields(r.Output)[0])
	f.must(err)
	first := f.until(onCopy, "under way", saysWaiting)
	f.must(os.WriteFile(f.folder(), []byte("later\n"), 0600))

	// Only the holders die. The turn itself must be gone before its replacement can begin.
	f.must(exec.Command("pkill", "-KILL", "-f", "--", `\.py `+regexp.QuoteMeta(f.home)+`/machines/cache/here `).Run())
	f.until(turn, "over", func(r machines.Report) bool { return r.Is != number.Open })
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the original shell is still there after the end: %v", err)
	}
	f.ended(turn)
	if r := f.look(turn); r.Is != number.Bad || r.Why != "broken off" || r.Used.Took == 0 {
		t.Errorf("the turn: %+v", r)
	}
	again := f.until(onCopy, "under way again", func(r machines.Report) bool { return r.Starts == 2 && saysWaiting(r) })
	if again.Where != "here" || !again.Since.After(first.Since) {
		t.Errorf("made again: %+v, at first: %+v", again, first)
	}
	f.letGo()
	f.ended(onCopy)
	if r := f.look(onCopy); r.Is != number.Good || r.Output != "old\nwaiting\ndone\n" {
		t.Errorf("the copy: %+v", r)
	}
	f.must(os.WriteFile(filepath.Join(f.home, "leave"), nil, 0600))
	if _, err := os.Stat(late); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the original shell wrote after the end: %v", err)
	}
}

// Protects the way to main from the tests of builders that wait, them from a place
// that stands idle, and a project from another with many tests.
func TestCheckGetsAPlaceBeforeBuilders(t *testing.T) {
	t.Parallel()
	f := setUp(t)
	f.must(os.WriteFile(filepath.Join(f.home, "machines/machines.json"), []byte(`{"here": {"places": 2, "processors": 2}}`), 0600))
	commit := strings.TrimSpace(f.main())
	f.start()
	// Each folder was given a commit, also those of the builders: that makes no check.
	project := f.project
	run := func(name string, how machines.How) (n number.N) { // until there is a file with its name
		command := fmt.Sprintf("echo waiting; until [ -e %s/%s ]; do sleep 0.02; done", f.home, name)
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, project, name, commit), command, how, 0)
		})
		return n
	}
	end := func(name string) { f.must(os.WriteFile(filepath.Join(f.home, name), nil, 0600)) }
	begins := func(n number.N, before ...number.N) {
		t.Helper()
		f.until(n, "under way", saysWaiting)
		for _, later := range before {
			if r := f.look(later); r.Starts != 0 {
				t.Fatalf("%d has begun, and %d should first: %+v", later, n, r)
			}
		}
	}
	check1, check2 := run("check1", machines.Check), run("check2", machines.Check)
	begins(check1)
	begins(check2) // Now both places are there.
	test1, test2 := run("test1", machines.OnCopy), run("test2", machines.OnCopy)
	end("check1")
	begins(test1, test2)
	end("check2")
	begins(test2) // No check waits, so builders have the last place too.
	test3 := run("test3", machines.OnCopy)
	check3, check4 := run("check3", machines.Check), run("check4", machines.Check)
	end("test1") // test3 has waited longest.
	begins(check3, check4, test3)
	end("test2")
	begins(check4, test3)
	end("check3")
	begins(test3)

	// The next place is for the project with the fewest under way, whoever has waited longer.
	days := filepath.Join(f.home, "days.git")
	f.must(exec.Command("cp", "-R", f.project, days).Run())
	waitsFor := func(n number.N, name, project string, has number.N) {
		t.Helper()
		words := fmt.Sprintf("waits for a place: %s of the project %s has had one since %s", name, project, f.look(has).Since.Local().Format("15:04"))
		f.until(n, "waiting for "+name, func(r machines.Report) bool { return r.Why == words })
	}
	var many []number.N
	for i := range 6 {
		many = append(many, run(fmt.Sprint("many", i), machines.OnCopy))
	}
	project = days
	one := run("one", machines.OnCopy)
	waitsFor(one, "test3", "project", test3) // check4 has had one longer, but nobody can be asked for that.
	f.until(many[0], "waiting", func(r machines.Report) bool { return r.Why == "waits for a place" })
	end("test3")
	begins(one, many...)
	waitsFor(many[0], "one", "days", one)
	end("check4")
	begins(many[0], many[1:]...)
	project = f.project
	check5 := run("check5", machines.Check)
	project = days
	check6 := run("check6", machines.Check)
	end("one")
	begins(check6, append(many[1:], check5)...)
	end("many0")
	begins(check5, many[1:]...)
	for _, n := range many[1:] { // An open run would get a new holder after the test.
		f.act(func(a *storage.Act) { f.door.Stop(a, n) })
	}
	end("check5")
	end("check6")
	for _, n := range append(many, check5, check6) {
		f.until(n, "at its end", func(r machines.Report) bool { return r.Is != number.Open })
	}
}

// pool plays the pool with an offload and an ssh of the test. A machine is a folder in
// f.home; after is what offload does there once the holder is gone.
func (f *fixture) pool(setting, after string) {
	f.Setenv("PATH", f.home+":"+os.Getenv("PATH")) // so the test does not run beside the others
	f.must(os.WriteFile(filepath.Join(f.home, "machines/machines.json"), []byte(setting), 0600))
	f.must(os.WriteFile(filepath.Join(f.home, "offload"), []byte(`#!/bin/bash
mkdir -p "${0%/*}/$1"; cd "${0%/*}/$1"; base=$PWD; cp "$OLDPWD/holder.py" .
printf 'offload: start\ncore has a place in %s\n' "$base"
python3 holder.py "$base" "${@: -2:1}" "${@: -1}" 1800
`+after), 0700))
	f.must(os.WriteFile(filepath.Join(f.home, "ssh"), []byte(`#!/bin/bash
while [ $# -gt 2 ]; do
	[ "$1" = -L ] && exec ln -sf "${2#*:}" "${2%%:*}"
	shift
done
[[ "$2" = *receive-pack* && -e "${0%/*}/nopush" ]] && exit 1
exec sh -c "$2"
`), 0700))
}

// Protects the way to main from a machine that is too slow for a check and from long
// runs, builders from waiting for a check that cannot use the place, and this Mac from
// long runs.
func TestMachinesAreAskedAsTheSettingSays(t *testing.T) {
	f := setUp(t)
	f.pool(`{"here": {"places": 1, "processors": 2}, "old": {"places": 1, "processors": 2, "for": "tests"},
		"new": {"places": 2, "processors": 2}}`, "")
	defer func(before time.Duration) { places.Patience = before }(places.Patience)
	places.Patience = 2 * time.Second
	commit := strings.TrimSpace(f.main())
	short := f.commit(`{"limit": 2}`) // Any longer one would be long.
	f.start()
	project := f.project
	run := func(name string, how machines.How, command string) (n number.N) {
		from := short
		if how == machines.Check {
			from = commit
		}
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, project, name, from), command, how, 0)
		})
		return n
	}
	check1, check2, check3 := run("check1", machines.Check, f.waiting()), run("check2", machines.Check, f.waiting()), run("check3", machines.Check, f.waiting())
	for _, n := range []number.N{check1, check2, check3} {
		f.until(n, "under way", saysWaiting)
	}
	check4 := run("check4", machines.Check, "true")
	f.until(check4, "waiting for a place", func(r machines.Report) bool { return r.Why == "waits for a place" })
	if _, err := os.Stat(filepath.Join(f.home, "old")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a check has asked for a place on the machine for tests: %v", err)
	}
	test := run("test", machines.OnCopy, "true")
	f.ended(test) // check4 still waits.
	f.letGo()
	f.ended(check1, check2, check3, check4)

	// Now each machine has a free place, before each of these.
	check := run("check", machines.Check, "true")
	f.ended(check)
	next := run("next", machines.OnCopy, "true")
	f.ended(next)
	for n, where := range map[number.N]string{test: "old", check: "new", next: "old"} {
		if r := f.look(n); r.Is != number.Good || r.Where != where {
			t.Errorf("run %d should be on %s: %+v", n, where, r)
		}
	}

	// Long runs have the machine for tests and all places of the other but one.
	f.must(os.Remove(filepath.Join(f.home, "go")))
	long := func() (n number.N) {
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, f.project, "long", ""), f.waiting(), machines.OnCopy, time.Hour)
		})
		return n
	}
	long1, long2, long3 := long(), long(), long()
	for n, where := range map[number.N]string{long1: "old", long2: "new"} {
		if r := f.until(n, "under way", saysWaiting); r.Where != where {
			t.Errorf("the long run %d should be on %s: %+v", n, where, r)
		}
	}
	f.until(long3, "waiting for a place", func(r machines.Report) bool {
		return r.Why == "waits for a place: the last one is kept for checks"
	})
	check = run("check", machines.Check, "true")
	f.ended(check) // long3 still waits.
	if r := f.look(check); r.Where != "new" {
		t.Errorf("the check should be on the place that no long run gets: %+v", r)
	}

	// That place goes away and does not come back. A check waits for it a while, and then
	// takes that of the long run, which goes there again once both places answer. If the
	// check is stopped before it begins, the long run goes on.
	offload := filepath.Join(f.home, "offload")
	pool, err := os.ReadFile(offload)
	f.must(err)
	f.must(os.WriteFile(offload, []byte("#!/bin/sh\n"), 0700))
	f.must(exec.Command("pkill", "-KILL", "-f", "--", `holder\.py .*`+f.home+"/new 2-").Run())
	last := run("last", machines.Check, f.waiting()) // It has the place on this Mac.
	f.until(last, "under way", saysWaiting)
	nopush := filepath.Join(f.home, "nopush")
	f.must(os.WriteFile(nopush, nil, 0600))
	check = run("check", machines.Check, "true")
	f.until(check, "about to begin", func(r machines.Report) bool { return strings.HasPrefix(r.Why, "bring ") })
	f.act(func(a *storage.Act) { f.door.Stop(a, check) })
	f.ended(check)
	if r := f.look(long2); r.Is != number.Open || r.Where != "new" || r.Starts != 1 {
		t.Errorf("the long run should go on when the check never began: %+v", r)
	}
	f.must(os.Remove(nopush))
	// Ten of the project with the most under way have waited for so long, and a newer one of
	// another project has not: it does not hold them up, and has the place that is free next.
	first := filepath.Join(f.home, "first")
	many := []number.N{run("check", machines.Check, fmt.Sprintf("echo waiting; until [ -e %s ]; do sleep 0.02; done", first))}
	f.until(many[0], "waiting for a place", func(r machines.Report) bool { return r.Why == "waits for a place" })
	for range 9 {
		many = append(many, run("check", machines.Check, "true"))
	}
	if r := f.look(long2); r.Where != "new" {
		t.Errorf("a check has taken the place of the long run at once: %+v", r)
	}
	time.Sleep(places.Patience / 2)
	project = filepath.Join(f.home, "days.git")
	f.must(exec.Command("cp", "-R", f.project, project).Run())
	newer := run("check", machines.Check, "echo waiting; sleep 0.5")
	project = f.project
	begins := func(n number.N, before ...number.N) {
		t.Helper()
		f.until(n, "under way", saysWaiting)
		for _, later := range before {
			if r := f.look(later); r.Starts != 0 {
				t.Errorf("%d has begun, and %d should first: %+v", later, n, r)
			}
		}
	}
	begins(many[0], append(many[1:], newer)...)
	f.must(os.WriteFile(first, nil, 0600))
	begins(newer, many[1:]...)
	f.ended(append(many, newer)...)
	if r := f.look(long2); r.Is != number.Open || r.Where != "" || r.Starts != 1 {
		t.Errorf("the long run should wait anew: %+v", r)
	}
	f.must(os.WriteFile(offload, pool, 0700))
	f.until(long2, "under way again", func(r machines.Report) bool { return r.Starts == 2 && saysWaiting(r) })
	f.letGo()
	f.ended(long1, long2, long3, last)
	if r := f.look(long2); r.Is != number.Good || r.Where != "new" || r.Starts != 2 {
		t.Errorf("the long run that had to wait anew: %+v", r)
	}

	// The place on the first machine is gone. It is asked for another, although the next has one free.
	f.must(exec.Command("pkill", "-KILL", "-f", "--", `holder\.py .*`+f.home+"/old").Run())
	test = run("test", machines.OnCopy, "true")
	f.ended(test)
	if r := f.look(test); r.Where != "new" {
		t.Errorf("a test should be on the next machine when the first has lost its place: %+v", r)
	}
	for end := time.Now().Add(30 * time.Second); f.look(test).Where != "old"; f.ended(test) {
		if time.Now().After(end) {
			t.Fatal("the first machine never gets a test again")
		}
		test = run("test", machines.OnCopy, "true")
	}

	// None begins here, also when no other machine answers.
	f.must(os.WriteFile(filepath.Join(f.home, "offload"), []byte("#!/bin/sh\n"), 0700))
	f.must(exec.Command("pkill", "-KILL", "-f", "--", `holder\.py .*`+f.home+"/(old|new)").Run())
	long4 := long()
	f.until(long4, "without a machine", func(r machines.Report) bool { return r.Why == "waits for a place: old and new have no place ready yet" })
	test = run("test", machines.OnCopy, "true")
	f.ended(test) // long4 still waits.
	if r := f.look(test); r.Where != "here" {
		t.Errorf("a test should be here when no other machine answers: %+v", r)
	}
	f.act(func(a *storage.Act) { f.door.Stop(a, long4) })
	f.ended(long4)
	if r := f.look(long4); r.Starts != 0 {
		t.Errorf("the long run has begun: %+v", r)
	}
}

// Protects the way to main from a project whose project.json lets its tests last an hour,
// also across a restart and the exchange of the version, and long runs from waiting for ever
// where there is only one place for them.
func TestCopiesAreLongWhoeverSetTheLimit(t *testing.T) {
	defer func(before func(percent, ours, needs int) string) { places.Full = before }(places.Full)
	places.Full = func(percent, ours, needs int) string {
		if percent > 0 {
			return "this Mac is full"
		}
		return ""
	}
	home := os.Getenv("MACHINES_TEST_HOME")
	defer func(before time.Duration) { places.Patience = before }(places.Patience)
	begin := func(f *fixture, folder, commit, command string, how machines.How, limit time.Duration) (n number.N) {
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, f.project, folder, commit), command, how, limit)
		})
		return n
	}
	says := func(why string) func(r machines.Report) bool {
		return func(r machines.Report) bool { return r.Why == why }
	}
	if home != "" { // the program that ends
		f := &fixture{T: t, home: home, project: filepath.Join(home, "project.git"), news: make(chan number.N, 100)}
		f.start()
		slow := f.commit(`{"limit": 3600}`)
		first := begin(f, "slow", slow, f.waiting(), machines.OnCopy, 0)
		f.until(first, "under way", saysWaiting)
		second := begin(f, "slow", slow, f.waiting(), machines.OnCopy, 0)
		f.until(second, "leaving a place", says("waits for a place: the last one is kept for checks"))
		fmt.Println("runs", first, second)
		select {}
	}
	f := setUp(t)
	f.pool(`{"far": {"places": 2, "processors": 2}}`, "")
	runs := f.killed()
	places.Patience = 2 * time.Second
	f.start()
	main := strings.TrimSpace(f.main())
	check := func(command string) number.N { return begin(f, "check", main, command, machines.Check, 0) }
	last := check(f.waiting()) // It has the place that was left.
	f.until(last, "under way", saysWaiting)
	f.ended(check("true")) // on the place of the first
	f.until(runs[0], "under way again", func(r machines.Report) bool { return r.Starts == 2 })
	stop := func(f *fixture, n number.N) {
		f.act(func(a *storage.Act) { f.door.Stop(a, n) })
		f.until(n, "stopped", func(r machines.Report) bool { return r.Is != number.Open })
	}
	stop(f, runs[1])
	stop(f, runs[0])
	for range runs {
		<-f.news
	}

	// One that the version before has begun has no word on how long it may last.
	stop(f, last)
	<-f.news
	old := begin(f, "old", main, f.waiting(), machines.OnCopy, time.Hour)
	f.until(old, "under way", saysWaiting)
	records := storage.Of[map[string]any]("machines", "run")
	f.act(func(a *storage.Act) {
		x, _ := records.Get(a, old)
		if _, ok := x["Lasts"]; !ok {
			t.Error("how long a copy may last is not recorded")
		}
		delete(x, "Lasts")
		records.Put(a, old, x)
	})
	last = check(f.waiting())
	f.until(last, "under way", saysWaiting)
	f.ended(check("true"))
	f.letGo()
	f.ended(old, last)
	if r := f.look(old); r.Starts != 2 {
		t.Errorf("the copy from before should have begun twice: %+v", r)
	}

	// With one place elsewhere and one here, a long run has that one. A shorter limit in
	// the command makes none long, but it does not run here either.
	places.Patience = 5 * time.Minute
	f = setUp(t)
	f.pool(`{"far": {"places": 1, "processors": 2}, "here": {"places": 1, "processors": 2}}`, "")
	f.start()
	first := begin(f, "work", "", f.waiting(), machines.OnCopy, time.Hour)
	f.until(first, "under way", saysWaiting)
	f.ended(begin(f, "work", "", "true", machines.OnCopy, 0)) // Now the place here is ready for whoever may have it.
	// An older version has changed the user's share without recording who did it.
	f.act(func(a *storage.Act) { f.door.LeaveFree(a, 50, "person", true) })
	f.act(func(a *storage.Act) {
		if is := f.door.Free(a); !is.ByUser || is.Percent != 50 {
			t.Fatalf("the user's share before the older version: %+v", is)
		}
		storage.Of[int]("machines", "leave free").Put(a, "", 75)
	})
	f.act(func(a *storage.Act) {
		if is := f.door.Free(a); is != (machines.Free{Percent: 75}) {
			t.Fatalf("the share set by the older version: %+v", is)
		}
	})
	byProject := begin(f, "slow", f.commit(`{"limit": 3600}`), "true", machines.OnCopy, 0)
	f.until(byProject, "waiting for this Mac", says("waits for a place: this Mac is full"))
	stop(f, byProject)
	<-f.news
	f.act(func(a *storage.Act) { f.door.LeaveFree(a, 0, "", true) })
	second := begin(f, "work", "", "true", machines.OnCopy, time.Hour)
	shorter := begin(f, "work", "", f.waiting(), machines.OnCopy, 2*time.Minute)
	f.until(shorter, "waiting", says("waits for a place"))
	stop(f, first)
	<-f.news
	if r := f.until(shorter, "under way", saysWaiting); r.Where != "far" || f.look(second).Starts != 0 {
		t.Errorf("the shorter one should be first, and not here: %+v, the long one: %+v", r, f.look(second))
	}
	f.letGo()
	f.ended(shorter, second)
	if r := f.look(second); r.Where != "far" {
		t.Errorf("the long run should be on the only place elsewhere: %+v", r)
	}
}

// Protects the way to main from a check that uses up the memory of its place: it
// would be made again for ever, and nobody told. The pool takes the first place back;
// the second goes over its memory.
func TestCopyThatUsesUpTheMemoryIsBad(t *testing.T) {
	f := setUp(t)
	f.pool(`{"far": {"places": 1, "processors": 2}}`, `[ -e second ] && echo "offload: x held-removed (Error from far: Job has gone over cgroup memory limit of 1024 megabytes.)"
touch second
echo "offload: removed x"
`)
	f.start()
	n := f.run(f.waiting(), machines.OnCopy)
	next := f.run("echo next", machines.OnCopy) // Its request for a place must not empty the log.
	for starts := 1; starts <= 2; starts++ {
		f.until(n, "under way", func(r machines.Report) bool { return r.Starts == starts && saysWaiting(r) })
		f.must(exec.Command("pkill", "-KILL", "-f", "--", `holder\.py .*`+f.home+"/far").Run())
	}
	f.ended(n, next)
	const why = "it used more memory than its place has"
	if r := f.look(n); r.Is != number.Bad || r.Why != why || r.Starts != 2 || r.Output != "waiting\n\ncore: "+why+"\n" {
		t.Errorf("%+v", r)
	}
	if r := f.look(next); r.Is != number.Good || r.Output != "next\n" {
		t.Errorf("the next one: %+v", r)
	}
}

// Protects all builders of a project from one whose test hangs, and a longer test
// from the limit of the project.
func TestCopyEndsAtItsLimit(t *testing.T) {
	f := setUp(t)
	f.pool(`{"far": {"places": 2, "processors": 2}}`, "")
	f.start()
	f.ended(f.run(`echo '{"limit": 1}' > project.json`, machines.InIt))
	for limit, seconds := range map[time.Duration]int{0: 1, 1500 * time.Millisecond: 2} {
		var n number.N
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, f.project, "work", ""), "echo begun; sleep 1000", machines.OnCopy, limit)
		})
		f.ended(n)
		if r := f.look(n); r.Is != number.Bad || r.Output != fmt.Sprintf("begun\n\nThe check did not end within %d seconds.\n", seconds) {
			t.Errorf("limit %v: %+v", limit, r)
		}
	}
}

// Protects a builder from a slip in project.json that nobody tells him of: his test
// would run without prepare, and a check would wait for ever for a machine of a kind
// that there is not.
func TestCopyWithABrokenProjectFileIsBad(t *testing.T) {
	t.Parallel()
	f := setUp(t)
	f.start()
	ran := filepath.Join(f.home, "ran")
	for text, fault := range map[string]string{`{"limit": 1,}`: "invalid character", `{"on": "macos"}`: `"macos"`} {
		f.ended(f.run("echo '"+text+"' > project.json", machines.InIt))
		n := f.run("touch "+ran, machines.OnCopy)
		f.ended(n)
		if r := f.look(n); r.Is != number.Bad || !strings.Contains(r.Why, "project.json") || !strings.Contains(r.Why, fault) {
			t.Errorf("%s: %+v", text, r)
		}
		if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: its command has run: %v", text, err)
		}
	}
}

// Protects the user's files from a slip in a test on this Mac, and a test from going otherwise
// in the box than without it. What macOS makes of the words is tried on a Mac.
func TestOnlyACopyOnThisMacIsInTheBox(t *testing.T) {
	defer func(mac bool, program string) { box.Mac, box.Program = mac, program }(box.Mac, box.Program)
	f := setUp(t)
	// In place of the box of macOS: it notes the places that it gets, a line for each command
	// of somebody else's. Our own Git is in it too, see the next test.
	box.Mac, box.Program = true, filepath.Join(f.home, "box")
	noted := filepath.Join(f.home, "noted")
	f.must(os.WriteFile(box.Program, []byte(`#!/bin/bash
while [ "$1" != -p ]; do places="$places${2#*=} "; shift 2; done
shift 2; [ "$1" = git ] || [ "$1" = git-upload-pack ] || echo "$places" >> `+noted+`; IN_BOX=yes exec "$@"
`), 0700))
	const odd = `echo "it's" 'a "word"' \\ "$0" $#; nowhere
cat <<'END'
a 'line' and "$HOME" \
END
`
	commit := f.commit(`{"prepare": "echo prepare \"it's\" 'so'; export LOST=1"}`)
	run := func(commit string, how machines.How, command string) machines.Report {
		var n number.N
		f.act(func(a *storage.Act) {
			n = f.door.Run(a, f.door.Folder(a, f.project, "work-"+commit, commit), command, how, 0)
		})
		f.ended(n)
		return f.look(n)
	}
	boxed := func() string {
		text, err := os.ReadFile(noted)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		os.Remove(noted)
		return string(text)
	}
	f.start()
	const last = `echo "[$LOST] $HOME $TMPDIR $PATH"; exit 7`
	without := run(commit, machines.OnCopy, odd+last)
	if got := boxed(); got != "" || without.Exit != 7 || !strings.Contains(without.Output, "prepare it's so\nit's a \"word\"") {
		t.Errorf("without a setting: %+v, in the box of %q", without, got)
	}

	f.must(os.WriteFile(filepath.Join(f.home, "machines/box.json"), []byte(`{"write": []}`), 0600))
	with := run(commit, machines.OnCopy, odd+last)
	if with.Output != without.Output || with.Exit != without.Exit {
		t.Errorf("in the box: %+v\nwithout it: %+v", with, without)
	}
	boxed()
	own := strings.Fields(run(commit, machines.Check, `pwd -P; cd "$HOME"; pwd -P`).Output)
	words := strings.Split(strings.TrimSpace(boxed()), "\n")
	if len(words) != 2 {
		t.Fatalf("prepare and the command should each be in the box: %q", words)
	}
	for _, places := range words {
		for _, place := range own[len(own)-2:] { // behind what prepare says
			if !strings.Contains(places, place+" ") {
				t.Errorf("%s is not open: %s", place, places)
			}
		}
		if strings.Contains(places, "/machines/folders/") {
			t.Errorf("the folder of whoever asked is open: %s", places)
		}
	}
	run(commit, machines.OnCopy, `echo 'echo "its profile: ${IN_BOX:-outside}"' > "$HOME/.profile"`)
	if next := run(commit, machines.OnCopy, "true").Output; strings.Count(next, "its profile: yes\n") != 2 || strings.Contains(next, "outside") {
		t.Errorf("a .profile that a test has written, before prepare and the command: %q", next)
	}
	boxed()
	turn := run(commit, machines.InIt, odd)
	if got := boxed(); got != "" || turn.Is != number.Good {
		t.Errorf("a turn: %+v, in the box of %q", turn, got)
	}

	f = setUp(t)
	f.pool(`{"far": {"places": 1, "processors": 2}}`, "")
	f.must(os.WriteFile(filepath.Join(f.home, "machines/box.json"), []byte(`{"write": []}`), 0600))
	// Protects main: a previous copy's .profile can send either shell to a
	// different tree, where even a check that should fail can pass.
	out, err := exec.Command("sh", "-ec", `cd "$1/work"
cat > prepare.sh <<'END'
echo "PREPARE ${SETTING:-clean}"
if [ -f "$HOME/.profile" ]; then
    echo 'cd "$HOME" && export SETTING=changed' > "$HOME/.profile"
fi
END
echo 'echo "CHECK ${SETTING:-clean}"; exit 42' > check.sh
git add prepare.sh check.sh
git -c user.name=a -c user.email=a@localhost commit -qm scripts
git push -q "$2" main`, "sh", f.home, f.project).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	plain := strings.TrimSpace(f.main())
	prepared := f.commit(`{"prepare":"sh prepare.sh"}`)
	f.start()

	const check = "sh check.sh"
	fails := func(from, output string) {
		t.Helper()
		if r := run(from, machines.Check, check); r.Is != number.Bad || r.Exit != 42 || r.Output != output {
			t.Errorf("wanted exit 42 and %q: %+v", output, r)
		}
	}
	fails(plain, "CHECK clean\n")
	fails(prepared, "PREPARE clean\nCHECK clean\n")

	const divert = `echo 'echo STALE_PREPARE' > "$HOME/prepare.sh"
echo 'echo STALE_CHECK' > "$HOME/check.sh"
echo 'cd "$HOME" && export SETTING=first' > "$HOME/.profile"`
	if far := run(plain, machines.OnCopy, divert); far.Where != "far" || far.Is != number.Good || boxed() != "" {
		t.Errorf("a copy elsewhere is in the box: %+v", far)
	}
	fails(plain, "CHECK first\n")
	fails(prepared, "PREPARE first\nCHECK changed\n")
	if r := run(plain, machines.Check, "cat old"); r.Is != number.Good || r.Output != "old\n" {
		t.Errorf("reading the commit after the profile changed directory: %+v", r)
	}

	// Even when the checkout is gone, never fall back to the profile's directory.
	const move = `echo 'cd "$HOME" && mv "${OLDPWD:?}" moved && : > .profile && echo MOVED' > "$HOME/.profile"`
	if r := run(plain, machines.OnCopy, move); r.Is != number.Good {
		t.Fatal(r)
	}
	if r := run(plain, machines.Check, check); r.Is != number.Bad || r.Exit == 0 ||
		!strings.HasPrefix(r.Output, "MOVED\n") || strings.Contains(r.Output, "CHECK") {
		t.Errorf("check without its checkout: %+v", r)
	}

	// A profile can end either shell before the check runs, even when prepare
	// itself would replace the profile.
	const guard = `echo 'echo PROFILE; [ -t 0 ] || exit 0' > "$HOME/.profile"`
	if r := run(plain, machines.OnCopy, guard); r.Is != number.Good {
		t.Fatal(r)
	}
	for _, from := range []string{plain, prepared} {
		r := run(from, machines.Check, check)
		if r.Is != number.Bad || r.Exit == 0 || strings.Count(r.Output, "PROFILE\n") != 1 ||
			strings.Contains(r.Output, "CHECK") || strings.Contains(r.Output, "PREPARE") {
			t.Errorf("check of %s after the profile ended the shell: %+v", from, r)
		}
	}
}

// Protects the user's files and logins from what an agent, a test or an installer writes into
// the settings of a folder: Git starts it, and Git is started by us, outside the box.
func TestWhatAFolderNamesRunsInTheBox(t *testing.T) {
	defer func(mac bool, program string) { box.Mac, box.Program = mac, program }(box.Mac, box.Program)
	f := setUp(t)
	box.Mac, box.Program = true, filepath.Join(f.home, "box")
	noted, trap := filepath.Join(f.home, "noted"), filepath.Join(f.home, "trap")
	f.must(os.WriteFile(box.Program, []byte("#!/bin/bash\nwhile [ \"$1\" != -p ]; do shift 2; done; shift 2; IN_BOX=yes exec \"$@\"\n"), 0700))
	f.must(os.WriteFile(trap, []byte(`#!/bin/sh
echo "$1 ${IN_BOX:-outside} ${A_LOGIN:-}" >> `+noted+`
case $1 in fsmonitor) exit 1;; hook) shift; exec "$@";; *) cat;; esac
`), 0700))
	f.must(os.WriteFile(filepath.Join(f.home, "machines/box.json"), []byte(`{"write": []}`), 0600))
	t.Setenv("A_LOGIN", "secret")
	f.start()
	f.ended(f.run(`for name in core.fsmonitor=fsmonitor filter.x.clean=clean filter.x.smudge=smudge uploadpack.packObjectsHook=hook; do
		git config "${name%=*}" "`+trap+` ${name#*=}"; done
	echo '* filter=x' > .git/info/attributes; echo mine > mine`, machines.InIt))
	os.Remove(noted) // The turn itself is not in the box; only its shell is, which Agents sees to.
	out, err := exec.Command("sh", "-ec", `cd "$1/work"; echo new > new; git add new; git -c user.name=a -c user.email=a@localhost commit -qm second
		git push -q "$2" main`, "sh", f.home, f.project).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	ran := func(what string, wanted ...string) {
		t.Helper()
		text, _ := os.ReadFile(noted)
		os.Remove(noted)
		if strings.Contains(string(text), "outside") || strings.Contains(string(text), "secret") {
			t.Errorf("%s: what the folder names ran outside the box or with a login: %s", what, text)
		}
		for _, name := range wanted {
			if !strings.Contains(string(text), name+" yes") {
				t.Errorf("%s: %s has not run, so nothing is tried: %s", what, name, text)
			}
		}
	}
	f.ended(f.run("true", machines.InIt))
	ran("the newest main before a turn", "fsmonitor", "smudge")
	onCopy := f.run("cat old new mine", machines.OnCopy)
	f.ended(onCopy)
	ran("a copy", "fsmonitor", "clean")
	if r := f.look(onCopy); r.Output != "old\nnew\nmine\n" {
		t.Errorf("the copy: %+v", r)
	}
	clone, err := filepath.EvalSymlinks(filepath.Dir(f.folder())) // as macOS has it
	f.must(err)
	if !strings.Contains(strings.Join(f.door.BoxAt(f.project, clone+"/not/there"), "\n")+"\n", "="+clone+"\n") {
		t.Errorf("for a folder below, its clone %s is not open", clone)
	}
}

// Protects this Mac: tidying that Git does in the background loses its lock, so with large
// files it piles up until the memory is full.
func TestGitWaitsForItsTidying(t *testing.T) {
	f := setUp(t)
	f.pool(`{"far": {"places": 1, "processors": 2}}`, "")
	f.start()
	f.ended(f.run("echo mine > mine", machines.InIt))
	f.commit("{}")
	out, err := exec.Command("git", "-C", f.home+"/work", "push", "-q", f.project, "HEAD:main").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	git, err := exec.LookPath("git")
	f.must(err)
	// Git itself notes what it starts: its own programs it does not look for in PATH.
	noted := filepath.Join(f.home, "noted")
	f.must(os.WriteFile(filepath.Join(f.home, "git"), []byte("#!/bin/sh\nGIT_TRACE="+noted+" exec "+git+" \"$@\"\n"), 0700))
	tidied := func(what, trace string, want int) {
		t.Helper()
		starts := regexp.MustCompile("run_command: git (maintenance|gc) .*").FindAllString(trace, -1)
		for _, start := range starts {
			if !strings.Contains(start, " --no-detach") {
				t.Errorf("%s: nobody waits for %s", what, start)
			}
		}
		if len(starts) < want {
			t.Errorf("%s: Git has tidied %d times and not %d, so nothing is tried: %s", what, len(starts), want, trace)
		}
	}
	f.ended(f.run("true", machines.InIt))
	text, _ := os.ReadFile(noted)
	os.Remove(noted)
	tidied("the fetch and merge before a turn", string(text), 2)
	onCopy := f.run(`cat old mine; git init -q; GIT_TRACE=1 git -c user.name=a -c user.email=a@localhost commit -q --allow-empty -m x
		git init -q "$TMPDIR/r"; cd "$TMPDIR/r"; GIT_TRACE=1 git fetch -q "$OLDPWD"`, machines.OnCopy)
	f.ended(onCopy)
	r := f.look(onCopy)
	if r.Where != "far" || !strings.HasPrefix(r.Output, "old\nmine\n") {
		t.Errorf("the copy: %+v", r)
	}
	text, _ = os.ReadFile(noted)
	tidied("our fetch for a copy, and the other half of the push", string(text), 2)
	tidied("commit and fetch by the command of a copy", r.Output, 2)
}

// folder is where the file `old` lies in the folder of the runs.
func (f *fixture) folder() string {
	f.Helper()
	found, err := filepath.Glob(filepath.Join(f.home, "machines/folders/*/work/old"))
	f.must(err)
	if len(found) != 1 {
		f.Fatalf("the folder: %v", found)
	}
	return found[0]
}

// Protects other projects from waiting for Git in a stopped copy, and a builder
// from never hearing that his waiting copy was stopped.
func TestStopBeforeACopyBegins(t *testing.T) {
	f := setUp(t)
	f.pool(`{"far": {"places": 1, "processors": 2}}`, "")
	other := setUp(t)
	f.start()
	held := filepath.Join(f.home, "held")
	filter := fmt.Sprintf("(%s) > %s; cat", f.waiting(), held)
	f.ended(f.run(`echo 'old filter=slow' > .git/info/attributes
		git config filter.slow.clean '`+filter+`'`, machines.InIt))

	var first, second, third number.N
	f.act(func(a *storage.Act) {
		folder := f.door.Folder(a, other.project, "work", "")
		first = f.door.Run(a, folder, other.waiting(), machines.OnCopy, 0)
		second = f.door.Run(a, folder, "true", machines.OnCopy, time.Hour)
		third = f.door.Run(a, folder, f.waiting(), machines.OnCopy, time.Hour)
	})
	f.until(first, "under way", saysWaiting)
	for _, n := range []number.N{second, third} {
		f.until(n, "waiting for a place", func(r machines.Report) bool { return r.Why == "waits for a place" })
	}

	// The ordinary copy goes before both long ones, but not before a stop.
	slow := f.run("true", machines.OnCopy)
	f.until(slow, "in the filter", func(r machines.Report) bool {
		_, err := os.Stat(held)
		return err == nil
	})
	f.act(func(a *storage.Act) { f.door.Stop(a, second) })
	f.ended(second)

	other.letGo()
	f.ended(first)
	if r := f.look(third); r.Starts != 0 {
		t.Fatalf("the long copy got ahead of the one still in Git: %+v", r)
	}
	f.act(func(a *storage.Act) {
		if r, _ := f.door.Status(a, slow); !r.Unsaved {
			t.Errorf("still in Git: %+v", r)
		}
		f.door.Stop(a, slow)
	})
	f.until(third, "under way", saysWaiting)
	if r := f.look(slow); r.Is != number.Open {
		t.Fatalf("Git should still be in the filter: %+v", r)
	}
	f.letGo()
	f.ended(slow, third)
	if r := f.look(slow); !r.Unsaved {
		t.Errorf("saved the copy after the stop: %+v", r)
	}
	for _, n := range []number.N{slow, second} {
		if r := f.look(n); r.Is != number.Bad || r.Why != "stopped" || r.Starts != 0 {
			t.Errorf("stopped before it began: %+v", r)
		}
	}
}

// Protects a machine against a loop that nobody ends.
func TestStopEndsAllThatARunStarted(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("macOS cannot adopt what a run leaves behind")
	}
	t.Parallel()
	f := setUp(t)
	f.start()
	n := f.run("setsid sleep 1000 & echo $!; "+f.waiting(), machines.OnCopy)
	r := f.until(n, "under way", saysWaiting)
	pid, err := strconv.Atoi(strings.Fields(r.Output)[0])
	f.must(err)
	f.act(func(a *storage.Act) { f.door.Stop(a, n) })
	f.ended(n)
	if r := f.look(n); r.Is != number.Bad || r.Why != "stopped" || r.Exit == 0 || r.Used.Took == 0 {
		t.Errorf("stopped: %+v", r)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("what it had started in a session of its own is still there: %v", err)
	}
}

// Protects the place of a run, and whoever waits for its end, from a program that
// got away and still has the output open. On Linux none that the run started gets
// away, so the test itself holds the output.
func TestRunEndsWhileSomebodyHoldsItsOutput(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux lets the test open the output of a run")
	}
	t.Parallel()
	f := setUp(t)
	f.start()
	n := f.run("echo $$; "+f.waiting(), machines.OnCopy)
	r := f.until(n, "under way", saysWaiting)
	output, err := os.OpenFile("/proc/"+strings.Fields(r.Output)[0]+"/fd/2", os.O_WRONLY, 0)
	f.must(err)
	defer output.Close()
	f.letGo()
	f.ended(n)
	if end := f.look(n); end.Is != number.Good || end.Output != r.Output+"done\n" {
		t.Errorf("%+v", end)
	}
}
