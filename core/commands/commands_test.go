package commands_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"core/agents"
	"core/commands"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker"
)

// program is `core serve` with stand-ins, in a process of its own: Serve ends
// only with its program, and a test may want to end it.
type program struct {
	home    string
	running *exec.Cmd
}

const homeOfProgram = "CORE_TEST_PROGRAM"

// newProgram has to be the first thing a test does. The process is this test
// again, and there newProgram serves and does not return. parts gives the
// stand-ins; the Store is added here.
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
		t.Fatal(commands.Serve(context.Background(), filepath.Join(home, "core.sock"), p))
	}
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
	came := make(chan answer, 1)
	go func() {
		var out bytes.Buffer
		exit := commands.Call(filepath.Join(p.home, "core.sock"), words, strings.NewReader(text), &out)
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

type anyRole struct{ documents.Door }

func (anyRole) Read(*storage.Act, string, string, int) (documents.Text, bool) {
	return documents.Text{}, true
}

const deadly = "the program ends before it answers this"

// orders writes each order that is opened into a file, which stays also when the
// act is not recorded.
type orders struct {
	tracker.Door
	file string
}

func (o orders) Open(a *storage.Act, _, _, _, text string, _ tracker.After) number.N {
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
	return a.Number()
}

// One order never gets two builders: a call waits for the program and is carried
// out once, and if its answer is lost, it is not sent again.
func TestCallIsCarriedOutOnce(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Agents: noAgents{}, Documents: anyRole{}, Tracker: orders{file: filepath.Join(home, "opened")}}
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
	if a := receive(t, p.call("last", "open", "builder")); a != (answer{"2\n", 0}) {
		t.Errorf("the call after it got %+v", a)
	}
	if got := opened(); got != "first\n"+deadly+"\nlast\n" {
		t.Errorf("opened in the end: %q", got)
	}
}
