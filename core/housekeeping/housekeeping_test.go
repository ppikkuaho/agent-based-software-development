package housekeeping_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"core/housekeeping"
	"core/housekeeping/internal/versions"
	"core/storage"
)

// before is the record of the pause as a version from before the pause of one project
// knows it.
type before struct {
	On    bool
	Why   string
	Since time.Time
}

var pauseBefore = storage.Of[before]("housekeeping", "pause")

// A project that somebody has stopped stands still until it is resumed, whatever
// happens to the others, to the program and to its version; and one that was resumed
// does not stop again. Each step is a program of its own, and the next one looks.
func TestPauseLastsUntilResume(t *testing.T) {
	home := t.TempDir()
	for _, step := range []struct{ do, paused, older string }{
		{"look", "[]", ""},
		{"pause a", "[a]", "Only for a,"},
		{"pause all", "[a b]", "somebody: why"},
		{"resume a", "[a b]", "somebody: why"},
		{"resume all", "[]", ""},
		{"pause all", "[a b]", "somebody: why"},
		{"pause a", "[a b]", "somebody: why"},
		{"resume all", "[a]", "Only for a,"},
		{"pause b", "[a b]", "Only for a b,"},
		{"resume a", "[b]", "Only for b,"},
		{"older pause", "[a b]", "older"},
		{"resume all", "[b]", "Only for b,"},
		{"older resume", "[]", ""},
		{"pause a", "[a]", "Only for a,"},
		{"resume a", "[]", ""},
	} {
		p := start(t, home)
		p.ask(step.do, new(any))
		p.kill()
		p = start(t, home)
		var is struct {
			Paused string
			Older  before
		}
		p.ask("paused", &is)
		p.kill()
		if is.Paused != step.paused || is.Older.On != (step.older != "") || !strings.HasPrefix(is.Older.Why, step.older) {
			t.Fatalf("after %q %s of a and b are paused, not %s, and an older version reads %+v", step.do, is.Paused, step.paused, is.Older)
		}
	}
}

// TestMain makes this program a stand-in for core where TestUse starts it, so that
// one can end or be killed as a whole, with all its loops.
func TestMain(m *testing.M) {
	if home := os.Getenv("STAND_IN_HOME"); home != "" {
		standIn(home)
	}
	os.Exit(m.Run())
}

// standIn answers each line on stdin with a line of JSON: `look` with what
// Look says, a line of the pause with what pauses says, any other with what Use says
// to it. It ends as core does.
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
					answer = d.Look(a)
					return nil
				}
				if is, ok := pauses(d, a, line); ok {
					answer = is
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

// pauses does what line says of the pause, if it does: `pause`, `resume` with all or a
// project, `older pause`, `older resume` as an older version records them. It answers
// which of a and b are paused, and what an older version reads.
func pauses(d housekeeping.Door, a *storage.Act, line string) (answer any, ok bool) {
	do, project, _ := strings.Cut(line, " ")
	if project == "all" {
		project = ""
	}
	older, _ := pauseBefore.Get(a, "only")
	switch {
	case line == "older pause":
		pauseBefore.Put(a, "only", before{true, "older", older.Since})
	case line == "older resume":
		pauseBefore.Put(a, "only", before{})
	case do == "pause":
		d.Pause(a, project, "somebody", false, "why")
	case do == "resume":
		d.Resume(a, project, "")
	case do != "paused":
		return nil, false
	}
	paused := slices.DeleteFunc([]string{"a", "b"}, func(p string) bool { return !d.Paused(a, p) })
	return map[string]any{"Paused": fmt.Sprint(paused), "Older": older}, true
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

// over waits until no version is coming any more, and gives what Look says.
func (p *program) over() (e housekeeping.Report) {
	p.t.Helper()
	for limit := time.Now().Add(20 * time.Second); time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
		e = housekeeping.Report{}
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
// on. Old versions and copies go meanwhile, but none from which a process runs. The
// test does with the files what keep.sh does between two programs.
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
	named := func(pattern string) []string { all, _ := filepath.Glob(in(pattern)); return all }
	is := func(current, next string) {
		t.Helper()
		if read("current") != current || read("next") != next {
			t.Errorf("current is %q and next %q, wanted %q and %q", read("current"), read("next"), current, next)
		}
	}
	must(os.WriteFile(filepath.Join(build, "core"), nil, 0700))
	// ready looks at what has to be there when a program has ended for next.
	// want is how many versions of today there are, each with its copy: all stay.
	ready := func(current string, want int) (next string) {
		t.Helper()
		next = read("next")
		is(current, next)
		if _, err := os.Stat(filepath.Join(next, "core")); err != nil || filepath.Dir(next) != in("versions") {
			t.Errorf("next is %q: %v", next, err)
		}
		if all := named("cache/before/2*"); len(all) != want || all[want-1] != in("cache/before/"+filepath.Base(next)+".db") {
			t.Errorf("the copies are %q, wanted %d, the last for %s", all, want, next)
		}
		if all := named("versions/2*"); len(all) != want {
			t.Errorf("the versions are %q, wanted %d", all, want)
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
		if e := p.over(); !reflect.DeepEqual(e, housekeeping.Report{Version: filepath.Dir(p.cmd.Path)}) {
			t.Errorf("it is up, and Look says %+v", e)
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
	text, err := os.ReadFile(named("cache/before/*")[0])
	must(err)
	must(os.WriteFile(filepath.Join(back, "records.db"), text, 0600))
	p = start(t, back)
	if e := p.over(); !reflect.DeepEqual(e, housekeeping.Report{Version: filepath.Dir(p.cmd.Path)}) {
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

	// Two old versions, one of them named by keep.sh install and with a process that
	// runs from it, and something that is not ours.
	const runs, idle, other = "19990101-000000", "19990102-000000.000", "1999"
	for _, name := range []string{runs, idle, other} {
		must(os.MkdirAll(in("versions/"+name+"/freehand"), 0700))
		write("cache/before/"+name+".db", "")
	}
	turn := exec.Command("sh", "-c", "read end", in("versions/"+runs+"/core"))
	hold, err := turn.StdinPipe()
	must(err)
	must(turn.Start())
	defer hold.Close()
	stay := func(folder, ending string, want ...string) {
		t.Helper()
		var got []string
		for _, path := range named(folder + "/1*") {
			got = append(got, strings.TrimSuffix(filepath.Base(path), ending))
		}
		if want = append([]string{other}, want...); !slices.Equal(got, want) {
			t.Errorf("of the old ones in %s %q are there, wanted %q", folder, got, want)
		}
	}

	// Broken off between the steps of a version that is up: with next still there,
	// and with next gone.
	second := begin(first, 2)
	write("current", second)
	comesUp(second)
	third := begin(second, 3)
	write("current", third)
	remove("next")
	comesUp(third)
	// The five newest stay, however old.
	stay("versions", "", runs, idle)
	stay("cache/before", ".db", runs, idle)

	// A version that ends on trial, three times the same build: keep.sh writes failed,
	// removes next and starts the one before. The reason is always that of this time.
	for i, old := range []struct{ versions, copies []string }{
		{[]string{runs, idle}, []string{idle}},
		{[]string{runs}, nil},
		{nil, nil}, // its process has ended
	} {
		if old.versions == nil {
			hold.Close()
			turn.Wait()
		}
		reason := fmt.Sprintf("panic: no such column\nthe %d. time", i+1)
		write("failed", begin(third, 4+i)+"\n"+reason)
		stay("versions", "", old.versions...)
		stay("cache/before", ".db", old.copies...)
		remove("next")
		p := start(t, home)
		if e := p.over(); !reflect.DeepEqual(e, housekeeping.Report{Version: filepath.Dir(p.cmd.Path), Failed: build, Reason: reason}) {
			t.Errorf("turned back, and Look says %+v", e)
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
		t.Errorf("without a copy Look says %+v", e)
	}
	is(third, "")
	p.kill()
}
