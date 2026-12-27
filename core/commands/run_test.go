package commands_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"core/agents"
	"core/commands"
	"core/machines"
	"core/number"
	"core/storage"
	"core/tracker"
)

// signs are files in the home of the program. With them the test and the
// stand-ins tell each other what has happened, also across two programs.
type signs string

func (s signs) set(name string) {
	if err := os.WriteFile(filepath.Join(string(s), name), nil, 0600); err != nil {
		panic(err)
	}
}

func (s signs) has(name string) bool {
	_, err := os.Stat(filepath.Join(string(s), name))
	return err == nil
}

// oneRun is a machine whose runs go on until the test says "ended".
type oneRun struct {
	machines.Door
	signs
	asked *storage.Act
}

func (m *oneRun) Run(a *storage.Act, f machines.Folder, command string, how machines.How, limit time.Duration) number.N {
	if f != "its folder" || command != "go test" || how != machines.OnCopy || limit != 0 {
		panic(fmt.Sprint("a wrong run: ", f, command, how, limit))
	}
	return a.Number()
}

func (m *oneRun) Status(a *storage.Act, n number.N) (machines.Report, bool) {
	m.asked = a
	m.set(fmt.Sprint("asked for ", n))
	const project = "/some/project.git"
	if m.has("saving") {
		return machines.Report{Project: project, Unsaved: true}, true
	}
	if !m.has("ended") {
		return machines.Report{Project: project, State: number.State{Why: "waits for a place"}}, true
	}
	return machines.Report{Project: project, State: number.State{Is: number.Bad}, Where: "srv1", Exit: 3,
		Used: machines.Used{Took: 12 * time.Second}}, true
}

func (m *oneRun) Stop(a *storage.Act, n number.N) {
	if a != m.asked {
		panic("the copy could have been saved between Status and Stop")
	}
	m.set(fmt.Sprint("stopped ", n))
}

func (m *oneRun) Look(a *storage.Act, n number.N) (machines.Report, bool) {
	r, ok := m.Status(a, n)
	if r.Is == number.Open {
		m.set("read while waiting")
		return r, ok
	}
	r.Output = "one is red"
	return r, ok
}

// oneAgent has a message waiting once the test says "message".
type oneAgent struct {
	agents.Door
	signs
}

func (x oneAgent) Look(*storage.Act, string) (agents.Report, bool) {
	return agents.Report{Project: "/some/project.git", Folder: "its folder", Waiting: x.has("message")}, true
}

// waits writes each Wait into a file.
type waits struct {
	tracker.Door
	file string
}

func (w waits) Wait(_ *storage.Act, who, text string, n number.N) error {
	f, err := os.OpenFile(w.file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, who, text, n); err != nil {
		panic(err)
	}
	return nil
}

// Even across an exchange the caller gets the result or a single follow-up.
// A copy not yet saved must be stopped before the caller can edit the folder.
func TestRunNeverLeavesAnAgentWaiting(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Machines: &oneRun{signs: signs(home)}, Agents: oneAgent{signs: signs(home)},
			Tracker: waits{file: filepath.Join(home, "waits")}}
	})
	t.Setenv("CORE_AGENT", "ann")
	home := signs(p.home)

	// The signs appear between programs, while the caller waits for run n.
	exchanged := func(n int, signs ...string) answer {
		t.Helper()
		p.start(t)
		came := p.call("", "run", "go test")
		for end := time.Now().Add(20 * time.Second); !home.has(fmt.Sprint("asked for ", n)); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("nobody asked for run %d", n)
			}
		}
		p.end()
		for _, sign := range signs {
			home.set(sign)
		}
		p.start(t)
		a := receive(t, came)
		p.end()
		for _, sign := range signs {
			if err := os.Remove(filepath.Join(p.home, sign)); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}

	if a := exchanged(1, "ended", "message"); a != (answer{"1\none is red\n1 on srv1: exit 3, 12 s\n", 3}) {
		t.Errorf("the run that ended gave %+v", a)
	}
	if home.has("waits") {
		t.Error("a run whose end was read made a Wait")
	}

	if a := exchanged(2, "message"); a != (answer{"2\n2 has not begun (waits for a place). You will be told when it ends; core read 2 shows it.\n", 75}) {
		t.Errorf("with a message waiting the answer was %+v", a)
	}
	home.set("saving")
	if a := exchanged(3, "message"); a != (answer{"3\n3: stop requested before its copy was saved. No test will run.\n", 1}) {
		t.Errorf("interrupted before saving: %+v", a)
	}
	p.start(t)
	since := fmt.Sprint(time.Now().Add(-10 * time.Minute).Unix())
	if a := receive(t, p.call("", "run", "wait", "4", since, "go test")); a != (answer{"4: stop requested before its copy was saved. No test will run.\n", 1}) {
		t.Errorf("ten minutes before saving: %+v", a)
	}
	p.end()
	for n := 1; n <= 4; n++ {
		if stopped := home.has(fmt.Sprint("stopped ", n)); stopped != (n >= 3) {
			t.Errorf("run %d: stop requested = %v", n, stopped)
		}
	}
	if home.has("read while waiting") {
		t.Error("waiting for a run read its output")
	}
	if got, _ := os.ReadFile(filepath.Join(p.home, "waits")); string(got) != "ann 2: core run 'go test' 2\n" {
		t.Errorf("the Waits were %q", got)
	}
}
