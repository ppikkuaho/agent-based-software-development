package housekeeping_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"core/housekeeping"
	"core/housekeeping/internal/versions"
	"core/storage"
)

// In a pause nothing reaches main, also after the program was started again.
func TestPauseLastsUntilResume(t *testing.T) {
	home := t.TempDir()
	// run is one run of the program, from its start to its end.
	run := func(when string, want bool, do func(d housekeeping.Door, a *storage.Act)) {
		t.Helper()
		s, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := housekeeping.New(s, func() {})
		s.Act(func(a *storage.Act) error {
			if got := d.Paused(a); got != want {
				t.Errorf("%s: Paused says %v", when, got)
			}
			return nil
		})
		s.Act(func(a *storage.Act) error { do(d, a); return nil })
	}
	run("at first", false, func(d housekeeping.Door, a *storage.Act) { d.Pause(a, "main is being moved") })
	run("after Pause", true, func(d housekeeping.Door, a *storage.Act) { d.Resume(a) })
	run("after Resume", false, func(housekeeping.Door, *storage.Act) {})
}

// TestMain makes this program a stand-in for core where TestUse starts it, so that
// one can end or be killed as a whole, with all its loops.
func TestMain(m *testing.M) {
	if home := os.Getenv("STAND_IN_HOME"); home != "" {
		standIn(home)
	}
	os.Exit(m.Run())
}

// exchange is what the record says; the version before has to understand it too.
type exchange struct{ Coming, Folder, Failed, Reason string }

var exchanges = storage.Of[exchange]("housekeeping", "version")

// standIn answers each line on stdin with a line of JSON: `look` with the record,
// any other with what Use says to it. It ends as core does.
func standIn(home string) {
	versions.Trial = time.Second
	s, err := storage.Open(home)
	if err != nil {
		panic(err)
	}
	ended := make(chan struct{}, 1)
	d := housekeeping.New(s, func() { ended <- struct{}{} })
	s.Act(func(a *storage.Act) error { d.Start(a); return nil })
	lines := make(chan string)
	go func() {
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			lines <- in.Text()
		}
		os.Exit(1) // the test is gone
	}()
	for {
		select {
		case line := <-lines:
			var answer any
			if err := s.Act(func(a *storage.Act) error {
				if line == "look" {
					answer, _ = exchanges.Get(a, "only")
					return nil
				}
				return d.Use(a, line)
			}); err != nil {
				answer = err.Error()
			}
			json.NewEncoder(os.Stdout).Encode(answer)
		case <-ended:
			s.Act(func(*storage.Act) error { os.Exit(0); return nil })
		}
	}
}

type program struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.Writer
	out *json.Decoder
}

func start(t *testing.T, home string) *program {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "STAND_IN_HOME="+home)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	return &program{t, cmd, in, json.NewDecoder(out)}
}

func (p *program) ask(line string, answer any) {
	p.t.Helper()
	fmt.Fprintln(p.in, line)
	if err := p.out.Decode(answer); err != nil {
		p.t.Fatalf("no answer to %s: %v", line, err)
	}
}

func (p *program) use(folder string) (refused string) {
	p.t.Helper()
	p.ask(folder, &refused)
	return refused
}

// over waits until no version is coming any more, and gives what the record says.
func (p *program) over() (e exchange) {
	p.t.Helper()
	for limit := time.Now().Add(20 * time.Second); time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
		e = exchange{}
		p.ask("look", &e)
		if e.Coming == "" {
			return e
		}
	}
	p.t.Fatalf("not over within 20 seconds: %+v", e)
	return e
}

func (p *program) kill() {
	p.cmd.Process.Kill()
	p.cmd.Wait()
}

// ends waits until it has ended by itself.
func (p *program) ends() {
	p.t.Helper()
	stop := time.AfterFunc(20*time.Second, func() { p.cmd.Process.Kill() })
	defer stop.Stop()
	if err := p.cmd.Wait(); err != nil {
		p.t.Fatalf("it does not end for the new version: %v", err)
	}
}

// A new version comes into use only when the records are safe, stays only when it
// has shown that it runs, and wherever the program is broken off, the exchange goes
// on. The test does with the files what keep.sh does between two programs.
func TestUse(t *testing.T) {
	home, build := t.TempDir(), t.TempDir()
	in := func(name string) string { return filepath.Join(home, "housekeeping", name) }
	read := func(name string) string {
		text, _ := os.ReadFile(in(name))
		return strings.TrimSuffix(string(text), "\n")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, text string) { t.Helper(); must(os.WriteFile(in(name), []byte(text+"\n"), 0600)) }
	remove := func(name string) { t.Helper(); must(os.RemoveAll(in(name))) }
	copies := func() []string { all, _ := filepath.Glob(in("cache/before/*")); return all }
	is := func(current, next string) {
		t.Helper()
		if read("current") != current || read("next") != next {
			t.Errorf("current is %q and next %q, wanted %q and %q", read("current"), read("next"), current, next)
		}
	}
	for _, name := range []string{"core", "core-freehand"} {
		must(os.WriteFile(filepath.Join(build, name), nil, 0700))
	}
	// ready looks at what has to be there when a program has ended for next.
	ready := func(current string, want int) (next string) {
		t.Helper()
		next = read("next")
		is(current, next)
		if _, err := os.Stat(filepath.Join(next, "core")); err != nil || filepath.Dir(next) != in("versions") {
			t.Errorf("next is %q: %v", next, err)
		}
		if all := copies(); len(all) != want || all[want-1] != in("cache/before/"+filepath.Base(next)+".db") {
			t.Errorf("the copies are %q, wanted %d, the last for %s", all, want, next)
		}
		return next
	}
	begin := func(current string, want int) (next string) {
		t.Helper()
		p := start(t, home)
		if refused := p.use(build); refused != "" {
			t.Fatal(refused)
		}
		p.ends()
		return ready(current, want)
	}
	comesUp := func(version string) {
		t.Helper()
		p := start(t, home)
		if e := p.over(); e != (exchange{}) {
			t.Errorf("it is up, and the record says %+v", e)
		}
		is(version, "")
		p.kill()
	}

	must(os.Mkdir(in(""), 0700))
	write("current", "the first")
	p := start(t, home)
	if p.use(t.TempDir()) == "" {
		t.Error("Use takes a folder without a version")
	}
	p.kill()
	first := begin("the first", 1)

	// Broken off before next was there: with the copy of the records, then without
	// it and with half a version.
	remove("next")
	start(t, home).ends()
	ready("the first", 1)
	remove("next")
	remove("cache/before")
	remove("versions/" + filepath.Base(first) + "/core")
	start(t, home).ends()
	ready("the first", 1)

	// The copy, put back, brings no version.
	back := t.TempDir()
	text, err := os.ReadFile(copies()[0])
	must(err)
	must(os.WriteFile(filepath.Join(back, "records.db"), text, 0600))
	p = start(t, back)
	if e := p.over(); e != (exchange{}) {
		t.Errorf("the copy says %+v", e)
	}
	p.kill()

	// On trial the one before stays the one in use, and a second Use is refused.
	p = start(t, home)
	if refused := p.use(build); !strings.Contains(refused, build) {
		t.Errorf("a second Use meanwhile says %q", refused)
	}
	is("the first", first)
	p.kill()
	comesUp(first)

	// Broken off between the steps of a version that is up: with next still there,
	// and with next gone.
	second := begin(first, 2)
	write("current", second)
	comesUp(second)
	third := begin(second, 3)
	write("current", third)
	remove("next")
	comesUp(third)

	// A version that ends on trial, three times the same build: keep.sh writes failed,
	// removes next and starts the one before. The reason is always that of this time.
	for i, want := range []int{4, 5, 5} {
		reason := fmt.Sprintf("panic: no such column\nthe %d. time", i+1)
		write("failed", begin(third, want)+"\n"+reason)
		remove("next")
		p := start(t, home)
		if e := p.over(); e != (exchange{Failed: build, Reason: reason}) {
			t.Errorf("turned back, and the record says %+v", e)
		}
		is(third, "")
		p.kill()
	}

	// Without a copy of the records no version comes into use.
	remove("cache/before")
	write("cache/before", "in the way")
	p = start(t, home)
	if refused := p.use(build); refused != "" {
		t.Fatal(refused)
	}
	if e := p.over(); e.Failed != build || e.Reason == "" {
		t.Errorf("without a copy the record says %+v", e)
	}
	is(third, "")
	p.kill()
}
