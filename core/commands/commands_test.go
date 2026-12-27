package commands_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"core/agents"
	"core/commands"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/projects"
	"core/storage"
	"core/tracker"
)

// program is `core serve` with stand-ins, in a process of its own, because a test
// may want to end it. SIGTERM ends the ctx of Serve.
type program struct {
	home    string
	running *exec.Cmd
}

const homeOfProgram = "CORE_TEST_PROGRAM"

// newProgram has to be the first thing a test does. The process is this test
// again, and there newProgram serves and does not return. parts gives the
// stand-ins; the Store is added here, and the real Projects, Housekeeping and Machines if parts has none.
func newProgram(t *testing.T, parts func(home string) commands.Parts) *program {
	t.Helper()
	if home := os.Getenv(homeOfProgram); home != "" {
		go func() { // the test may end without a chance to end its program
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
		store, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		p := parts(home)
		p.Store = store
		if p.Projects == nil {
			p.Projects = projects.New(store, func() projects.Orders { return p.Tracker })
			store.Act(func(a *storage.Act) error { p.Projects.Start(a); return nil })
		}
		if p.Housekeeping == nil {
			p.Housekeeping = housekeeping.New(store, nil)
		}
		if p.Machines == nil {
			p.Machines = machines.New(store, machines.Projects{}, nil)
		}
		ctx, _ := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		if err := commands.Serve(ctx, filepath.Join(home, "core.sock"), p); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	return emptyProgram(t)
}

func emptyProgram(t *testing.T) *program {
	t.Helper()
	home, err := os.MkdirTemp("", "core") // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	p := &program{home: home}
	t.Cleanup(func() {
		if p.running != nil {
			p.end()
		}
		os.RemoveAll(home)
	})
	return p
}

func (p *program) start(t *testing.T) {
	t.Helper()
	p.running = exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	p.running.Env = append(os.Environ(), homeOfProgram+"="+p.home)
	p.running.Stdout, p.running.Stderr = os.Stderr, os.Stderr
	if _, err := p.running.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := p.running.Start(); err != nil {
		t.Fatal(err)
	}
}

// end kills the program, if it has not ended by itself, and waits until it is gone.
func (p *program) end() {
	p.running.Process.Kill()
	p.running.Wait()
	p.running = nil
}

type answer struct {
	text string
	exit int
}

// call is one `core ...`. The answer comes through the channel.
func (p *program) call(text string, words ...string) <-chan answer {
	return p.callWith(strings.NewReader(text), words...)
}

func (p *program) callWith(in io.Reader, words ...string) <-chan answer {
	came := make(chan answer, 1)
	go func() {
		var out bytes.Buffer
		exit := commands.Call(filepath.Join(p.home, "core.sock"), words, in, &out)
		came <- answer{out.String(), exit}
	}()
	return came
}

func receive(t *testing.T, came <-chan answer) answer {
	t.Helper()
	select {
	case a := <-came:
		return a
	case <-time.After(20 * time.Second):
		t.Fatal("no answer came")
		panic("not reached")
	}
}

type noAgents struct{ agents.Door }

func (noAgents) Look(*storage.Act, string) (agents.Report, bool) { return agents.Report{}, false }

const deadly = "the program ends before it answers this"

// orders writes each order that is opened into a file, which stays also when the
// act is not recorded.
type orders struct {
	tracker.Door
	file string
}

func (o orders) Open(a *storage.Act, _, _, _, text string, _ tracker.After, _ agents.Effort) (number.N, error) {
	f, err := os.OpenFile(o.file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	if _, err := f.WriteString(text + "\n"); err != nil {
		panic(err)
	}
	f.Close()
	if text == deadly {
		os.Exit(3)
	}
	return a.Number(), nil
}

type shortOutput struct{ err error }

func (w shortOutput) Write(p []byte) (int, error) { return len(p) / 2, w.err }

// One order never gets two builders: a call waits for the program and is carried
// out once, and if its answer is lost, it is not sent again.
func TestCallIsCarriedOutOnce(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Agents: noAgents{}, Tracker: orders{file: filepath.Join(home, "opened")}}
	})
	t.Setenv("CORE_AGENT", "person")
	t.Setenv("CORE_PROJECT", "/some/project.git")
	opened := func() string {
		text, err := os.ReadFile(filepath.Join(p.home, "opened"))
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}

	came := p.call("first", "open", "builder")
	select {
	case a := <-came:
		t.Fatalf("without a program the answer was %+v", a)
	case <-time.After(500 * time.Millisecond):
	}
	p.start(t)
	if a := receive(t, came); a != (answer{"1\n", 0}) {
		t.Errorf("the call that waited got %+v", a)
	}
	if got := opened(); got != "first\n" {
		t.Errorf("opened after the wait: %q", got)
	}

	came = p.call(deadly, "open", "builder")
	p.running.Wait()
	p.start(t)
	a := receive(t, came)
	if a.exit != 1 || !strings.Contains(a.text, "may have been carried out") {
		t.Errorf("the call whose answer was lost got %+v", a)
	}

	socket := filepath.Join(p.home, "core.sock")
	for _, order := range []struct {
		text string
		err  error
	}{
		{"disk full", syscall.ENOSPC},
		{"short write", nil},
	} {
		exit := commands.Call(socket, []string{"open", "builder"}, strings.NewReader(order.text), shortOutput{order.err})
		if exit == 0 {
			t.Errorf("%s: a partial answer gave success", order.text)
		}
	}

	if a := receive(t, p.call("last", "open", "builder")); a != (answer{"4\n", 0}) {
		t.Errorf("the last call got %+v", a)
	}
	if got := opened(); got != "first\n"+deadly+"\ndisk full\nshort write\nlast\n" {
		t.Errorf("opened in the end: %q", got)
	}
}

// slow works on each order until the test lets it finish.
type slow struct {
	tracker.Door
	home string
}

func (s slow) Open(a *storage.Act, _, _, _, _ string, _ tracker.After, _ agents.Effort) (number.N, error) {
	if err := os.WriteFile(filepath.Join(s.home, "begun"), nil, 0600); err != nil {
		panic(err)
	}
	for !exists(filepath.Join(s.home, "finish")) {
		time.Sleep(10 * time.Millisecond)
	}
	return a.Number(), nil
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// No order is opened twice because the program was exchanged: when it is to end,
// the command in hand still gets its answer, and a later one waits for the next
// program. A caller who says nothing does not hold up the end.
func TestCommandInHandIsAnsweredAtTheEnd(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Agents: noAgents{}, Tracker: slow{home: home}}
	})
	t.Setenv("CORE_AGENT", "person")
	t.Setenv("CORE_PROJECT", "/some/project.git")
	socket := filepath.Join(p.home, "core.sock")
	until := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waited in vain until %s", what)
			}
		}
	}

	p.start(t)
	var silent net.Conn
	until("the program answers the door", func() (ok bool) {
		var err error
		silent, err = net.Dial("unix", socket)
		return err == nil
	})
	defer silent.Close()
	inHand := p.call("first", "open", "builder")
	until("the command is in hand", func() bool { return exists(filepath.Join(p.home, "begun")) })

	p.running.Process.Signal(syscall.SIGTERM)
	until("the socket is gone", func() bool { return !exists(socket) })
	later := p.call("later", "open", "builder")
	select {
	case a := <-later:
		t.Fatalf("the call after the end got %+v before there was a next program", a)
	case <-time.After(500 * time.Millisecond):
	}
	if err := os.WriteFile(filepath.Join(p.home, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if a := receive(t, inHand); a != (answer{"1\n", 0}) {
		t.Errorf("the command in hand got %+v", a)
	}
	ended := make(chan error, 1)
	go func() { ended <- p.running.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the program ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not end")
	}

	p.start(t)
	if a := receive(t, later); a != (answer{"2\n", 0}) {
		t.Errorf("the call after the end got %+v", a)
	}
}

// noPause has nothing to say but that there is no pause.
type noPause struct{ housekeeping.Door }

func (noPause) Look(*storage.Act) housekeeping.Report { return housekeeping.Report{} }

type nothingOpen struct{ tracker.Door }

func (nothingOpen) List(*storage.Act, string) []tracker.Item { return nil }

// A program that calls core and leaves its stdin open is not held up by a command
// that takes no text.
func TestCommandWithoutTextDoesNotWaitForStdin(t *testing.T) {
	p := newProgram(t, func(string) commands.Parts {
		return commands.Parts{Agents: noAgents{}, Tracker: nothingOpen{}, Housekeeping: noPause{}}
	})
	t.Setenv("CORE_AGENT", "person")
	t.Setenv("CORE_PROJECT", "/some/project.git")
	p.start(t)
	in, open := io.Pipe()
	defer open.Close()
	if a := receive(t, p.callWith(in, "list")); a != (answer{"Nothing is open.\n", 0}) {
		t.Errorf("list got %+v", a)
	}
}

type failedExchange struct{ housekeeping.Door }

func (failedExchange) Look(*storage.Act) housekeeping.Report {
	return housekeeping.Report{Failed: "/second", Reason: "second failed"}
}

// Two builds can be turned back between polls. Only the second caller can
// still learn why; the first must not take the lost result for success.
func TestUseWaitAfterTwoFailures(t *testing.T) {
	p := newProgram(t, func(string) commands.Parts {
		return commands.Parts{Housekeeping: failedExchange{}}
	})
	p.start(t)
	first := receive(t, p.call("", "use", "wait", "/first"))
	if first.exit != 1 || !strings.Contains(first.text, "what became of /first is not known any more") || strings.Contains(first.text, "second failed") {
		t.Errorf("the first caller got %+v", first)
	}
	second := receive(t, p.call("", "use", "wait", "/second"))
	if second.exit != 1 || !strings.Contains(second.text, "/second did not come into use: second failed") {
		t.Errorf("the second caller got %+v", second)
	}
}
