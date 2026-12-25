//go:build go1.25

package agents_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"core/agents"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

const project = "/projects/a.git"

// world is the program with the real Storage, and stand-ins that stay when the
// program is exchanged. The test plays the turns.
type world struct {
	t      *testing.T
	home   string
	store  *storage.Store
	door   agents.Door
	runs   []run
	rested []string
	paused bool
}

type run struct {
	machines.Report
	n      number.N
	folder machines.Folder
	line   string
}

// The stand-ins have what Agents calls; anything else would be a nil door.
type (
	itsMachines struct {
		machines.Door
		w *world
	}
	itsDocuments struct{ documents.Door }
	itsHouse     struct {
		housekeeping.Door
		w *world
	}
)

func (m itsMachines) Folder(_ *storage.Act, project, name, commit string) machines.Folder {
	return machines.Folder(project + " " + name + commit)
}

func (m itsMachines) Run(a *storage.Act, f machines.Folder, line string, _ machines.How) number.N {
	if agent := strings.Fields(string(f))[1]; m.w.front(agent) == "" {
		m.w.t.Errorf("a turn of %s begins, and what it begins with is not there", agent)
	}
	n := a.Number()
	m.w.runs = append(m.w.runs, run{n: n, folder: f, line: line})
	return n
}

func (m itsMachines) Look(_ *storage.Act, n number.N) (machines.Report, bool) {
	i := slices.IndexFunc(m.w.runs, func(r run) bool { return r.n == n })
	if i < 0 {
		return machines.Report{}, false
	}
	return m.w.runs[i].Report, true
}

func (itsDocuments) Read(_ *storage.Act, _, name string, _ int) (documents.Text, bool) {
	return documents.Text{Text: "text of " + name}, slices.Contains([]string{"role builder", "role architect", "role designer"}, name)
}

func (h itsHouse) Paused(*storage.Act) bool { return h.w.paused }

// inWorld runs do with a clock of its own: it stands still while anything works.
func inWorld(t *testing.T, do func(w *world)) {
	t.Setenv("HOME", "/home/it's me")
	home := filepath.Join(t.TempDir(), "with a space")
	synctest.Test(t, func(t *testing.T) {
		w := &world{t: t, home: home}
		w.open()
		defer func() { w.store.Close() }()
		do(w)
		synctest.Wait()
	})
}

func (w *world) open() {
	var err error
	if w.store, err = storage.Open(w.home); err != nil {
		w.t.Fatal(err)
	}
	w.door = agents.New(w.store, itsMachines{w: w}, itsDocuments{}, itsHouse{w: w},
		[]string{"CORE_HOME=" + w.home, "PATH=/its folder:/bin"},
		func(_ *storage.Act, agent string) { w.rested = append(w.rested, agent) })
}

// act returns when all that follows from the act has been done.
func (w *world) act(do func(a *storage.Act)) {
	w.store.Act(func(a *storage.Act) error { do(a); return nil })
	synctest.Wait()
}

func (w *world) tell(who, text string) (agent string) {
	w.act(func(a *storage.Act) { agent = w.door.Tell(a, project, who, text) })
	return agent
}

func (w *world) look(agent string) (r agents.Report) {
	w.act(func(a *storage.Act) { r, _ = w.door.Look(a, agent) })
	return r
}

// end ends the last turn. With exchanged it ends while the program is exchanged,
// and only Start can find it.
func (w *world) end(is number.Is, took time.Duration, exchanged bool) {
	r := &w.runs[len(w.runs)-1]
	if exchanged {
		w.store.Close()
	}
	r.Is, r.Used.Took, r.Output = is, took, "last words\n"
	if exchanged {
		w.open()
		w.act(w.door.Start)
		return
	}
	n := r.n
	w.act(func(a *storage.Act) { w.door.Changed(a, n) })
}

// front is what the agent's conversation begins with, "" if it is not there.
func (w *world) front(agent string) string {
	text, _ := os.ReadFile(filepath.Join(w.home, "agents/sessions", agent, "front"))
	return string(text)
}

// begins checks front.
func (w *world) begins(agent, want string) {
	w.t.Helper()
	if text := w.front(agent); text != want {
		w.t.Fatalf("%s begins with %q, not %q", agent, text, want)
	}
}

// inbox is what lies there unheard, in the order in which a turn takes it.
func (w *world) inbox(agent string) (files []string, texts []string) {
	folder := filepath.Join(w.home, "agents/sessions", agent, "inbox")
	for n := range 100 {
		file := filepath.Join(folder, fmt.Sprint(n))
		if text, err := os.ReadFile(file); err == nil {
			files, texts = append(files, file), append(texts, string(text))
		}
	}
	return files, texts
}

// hear does with the inbox what a turn does, and checks what it found.
func (w *world) hear(agent string, want ...string) {
	w.t.Helper()
	files, texts := w.inbox(agent)
	if !slices.Equal(texts, want) {
		w.t.Fatalf("the inbox has %q, not %q", texts, want)
	}
	for _, file := range files {
		if err := os.Rename(file, file+".heard"); err != nil {
			w.t.Fatal(err)
		}
	}
}

// stands checks how many turns have begun, all with the same line, and how often
// rested was called.
func (w *world) stands(agent string, runs, rested int) {
	w.t.Helper()
	if len(w.runs) != runs || len(w.rested) != rested {
		w.t.Fatalf("%d turns have begun and rested came %d times, not %d and %d", len(w.runs), len(w.rested), runs, rested)
	}
	line := `env -i 'HOME=/home/it'\''s me' 'USER=local' 'LOGNAME=local' 'CORE_HOME=` + w.home +
		`' 'PATH=/its folder:/bin' 'CORE_AGENT=` + agent + `' 'FREEHAND_HOME=` + w.home +
		`/agents' 'CLAUDE_CODE_PROMPT_CACHE_TTL=1h' 'core-freehand' 'claude-opus-5-6' 'medium'`
	for _, r := range w.runs {
		if r.line != line || r.folder != machines.Folder(project+" "+agent) {
			w.t.Fatalf("a turn began in %q with\n%s\nnot with\n%s", r.folder, r.line, line)
		}
	}
}

// Without this an agent could be left with a message, and nobody wakes it.
func TestMessageThatATurnMissedBeginsTheNext(t *testing.T) {
	for _, exchanged := range []bool{false, true} {
		t.Run(fmt.Sprintf("exchanged=%v", exchanged), func(t *testing.T) {
			inWorld(t, func(w *world) {
				builder := w.tell("builder", "the order")
				w.stands(builder, 1, 0)
				if r := w.look(builder); !r.AtWork || r.Waiting || r.Role != "builder" || r.Project != project {
					t.Errorf("with its order in front it stands so: %+v", r)
				}
				w.begins(builder, "text of role builder\n\nthe order")

				w.tell(builder, "just before the end")
				if r := w.look(builder); !r.AtWork || !r.Waiting {
					t.Errorf("at work, and a message is not heard: %+v", r)
				}
				w.stands(builder, 1, 0)
				w.end(number.Good, time.Hour, exchanged)
				w.stands(builder, 2, 0)

				w.hear(builder, "just before the end")
				w.end(number.Good, time.Hour, exchanged)
				w.stands(builder, 2, 1)
				if r := w.look(builder); r.AtWork || r.Waiting || r.Ended != "last words" {
					t.Errorf("at rest: %+v", r)
				}
				w.act(func(a *storage.Act) { // the same end once more, by both ways
					w.door.Start(a)
					w.door.Changed(a, w.runs[1].n)
				})
				w.stands(builder, 2, 1)
			})
		})
	}
}

// Without this a turn that broke off is silence, or is begun for ever.
func TestTurnThatBrokeOffIsBegunAgainOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		builder := w.tell("builder", "the order")
		w.begins(builder, "text of role builder\n\nthe order")
		w.tell(builder, "second")
		w.end(number.Bad, time.Second, false)
		w.stands(builder, 2, 0)

		time.Sleep(time.Hour) // it waits for its machine, which does not count
		w.end(number.Bad, 59*time.Second, false)
		time.Sleep(time.Hour)
		w.stands(builder, 2, 1)
		if !w.look(builder).Waiting {
			t.Error("the message that nobody heard is gone")
		}

		w.tell(builder, "third")
		w.stands(builder, 3, 1)
		w.hear(builder, "second", "third")
	})
}

// Without this there could be two architects, and nobody would notice.
func TestOneArchitectButADesignerForEachOrder(t *testing.T) {
	inWorld(t, func(w *world) {
		both := func(role string) (first, second string) {
			w.act(func(a *storage.Act) {
				first = w.door.Tell(a, project, role, "first")
				second = w.door.Tell(a, project, role, "second")
			})
			return first, second
		}
		w.paused = true // no turn begins
		architect, same := both("architect")
		later := w.tell("architect", "third")
		w.act(func(*storage.Act) { w.paused = false }) // in an act, because the loop reads it in one
		time.Sleep(time.Second)
		synctest.Wait()
		atWork := w.tell("architect", "fourth")
		if architect == "" || same != architect || later != architect || atWork != architect || len(w.runs) != 1 {
			t.Errorf("four orders reached %q, %q, %q and %q in %d turns", architect, same, later, atWork, len(w.runs))
		}
		if line := w.runs[0].line; !strings.Contains(line, " 'CORE_SHORTEN_AT=400000' ") {
			t.Errorf("its conversation would grow until the model's window is full: %s", line)
		}
		w.begins(architect, "text of role architect")
		w.hear(architect, "first", "second", "third", "fourth")

		var elsewhere string
		w.act(func(a *storage.Act) { elsewhere = w.door.Tell(a, "/projects/b.git", "architect", "first") })
		if elsewhere == architect {
			t.Error("two projects have the same architect")
		}
		if one, two := both("designer"); one == "" || one == two {
			t.Errorf("two orders reached the designers %q and %q", one, two)
		}
	})
}
