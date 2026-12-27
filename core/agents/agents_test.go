//go:build go1.25

package agents_test

import (
	"bytes"
	"encoding/json"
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

var lasting = []string{"architect", "manager", "planner", "coordinator", "qa-lead", "test-architect"}

// world is the program with the real Storage, and stand-ins that stay when the
// program is exchanged. The test plays the turns.
type world struct {
	t      *testing.T
	home   string
	store  *storage.Store
	door   agents.Door
	runs   []run
	rested []string
	paused []string // the projects
	alarms []string
	boxed  bool                      // the user has switched the box on
	texts  map[string]documents.Text // the charter, the current work and roles of the project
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
	itsDocuments struct {
		documents.Door
		w *world
	}
	itsHouse struct {
		housekeeping.Door
		w *world
	}
)

func (m itsMachines) Folder(_ *storage.Act, project, name, commit string) machines.Folder {
	return machines.Folder(project + " " + name + commit)
}

func (m itsMachines) Run(a *storage.Act, f machines.Folder, line string, _ machines.How, _ time.Duration) number.N {
	if agent := strings.Fields(string(f))[1]; m.w.front(agent) == "" {
		m.w.t.Errorf("a turn of %s begins, and what it begins with is not there", agent)
	}
	n := a.Number()
	m.w.runs = append(m.w.runs, run{n: n, folder: f, line: line})
	return n
}

func (m itsMachines) Box(_ *storage.Act, f machines.Folder, own ...string) []string {
	if m.w.boxed {
		return append([]string{"in the box of", string(f)}, own...)
	}
	return nil
}

func (m itsMachines) Status(a *storage.Act, n number.N) (machines.Report, bool) {
	r, ok := m.Look(a, n)
	r.Output = ""
	return r, ok
}

func (m itsMachines) Look(_ *storage.Act, n number.N) (machines.Report, bool) {
	i := slices.IndexFunc(m.w.runs, func(r run) bool { return r.n == n })
	if i < 0 {
		return machines.Report{}, false
	}
	return m.w.runs[i].Report, true
}

func (d itsDocuments) Read(_ *storage.Act, _, name string, _ int) (documents.Text, bool) {
	if text, ok := d.w.texts[name]; ok {
		return text, true
	}
	role, named := strings.CutPrefix(name, "role ")
	return documents.Text{Text: "text of " + name}, name == "every role" || named && slices.Contains(agents.Roles, role)
}

func (d itsDocuments) Look(_ *storage.Act, _, name string) (version int, at time.Time, by string, ok bool) {
	text, ok := d.w.texts[name]
	return text.Version, text.At, text.By, ok
}

func (h itsHouse) Paused(_ *storage.Act, project string) bool {
	return slices.Contains(h.w.paused, project)
}

func (h itsHouse) Alarm(text string) { h.w.alarms = append(h.w.alarms, text) }

// inWorld runs do with a clock of its own: it stands still while anything works.
func inWorld(t *testing.T, do func(w *world)) {
	t.Setenv("HOME", "/home/it's me")
	home := filepath.Join(t.TempDir(), "with a space")
	t.Setenv("TMPDIR", "/its/tmp/")
	synctest.Test(t, func(t *testing.T) {
		w := &world{t: t, home: home, texts: map[string]documents.Text{}}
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
	w.door = agents.New(w.store, itsMachines{w: w}, itsDocuments{w: w}, itsHouse{w: w},
		[]string{"CORE_HOME=" + w.home, "PATH=/its folder:/bin"},
		func(_ *storage.Act, agent string) { w.rested = append(w.rested, agent) })
}

// act returns when all that follows from the act has been done.
func (w *world) act(do func(a *storage.Act)) {
	w.store.Act(func(a *storage.Act) error { do(a); return nil })
	synctest.Wait()
}

func (w *world) tell(who, text string) (agent string) { return w.say("", who, text) }

func (w *world) say(by, who, text string) (agent string) {
	w.act(func(a *storage.Act) { agent = w.door.Tell(a, project, by, who, text, "") })
	return agent
}

func (w *world) look(agent string) (r agents.Report) {
	w.act(func(a *storage.Act) { r, _ = w.door.Look(a, agent) })
	return r
}

// end ends the last turn, which ran for an hour. With exchanged it ends while the
// program is exchanged, and only Start can find it.
func (w *world) end(is number.Is, exchanged bool) {
	r := &w.runs[len(w.runs)-1]
	if exchanged {
		w.store.Close()
	}
	r.Is, r.Used.Took, r.Output = is, time.Hour, "last words\n"
	if exchanged {
		w.open()
		w.act(w.door.Start)
		return
	}
	n := r.n
	w.act(func(a *storage.Act) { w.door.Changed(a, n) })
}

func (w *world) frontPath(agent string) string {
	home := filepath.Join(w.home, "agents")
	if slices.Contains(lasting, agent[:strings.LastIndexByte(agent, '-')]) {
		home = filepath.Join(home, "sessions/2")
	}
	return filepath.Join(home, "sessions", agent, "front")
}

// front is what the agent's conversation begins with, "" if it is not there.
func (w *world) front(agent string) string {
	text, _ := os.ReadFile(w.frontPath(agent))
	return string(text)
}

// A turn drops a repeated document by byte range, without reading the headings again.
func (w *world) indexed(path, name, before, text string) {
	w.t.Helper()
	data, err := os.ReadFile(path + ".index")
	if err != nil {
		w.t.Fatal(err)
	}
	if filepath.Base(path) == "front" {
		_, data, _ = bytes.Cut(data, []byte("\n")) // after the digest
	}
	var index map[string][2]int
	if err := json.Unmarshal(data, &index); err != nil {
		w.t.Fatal(err)
	}
	want := [2]int{len(before), len(before) + len(text)}
	if index[name] != want {
		w.t.Errorf("%s puts %q at %v, not %v", path, name, index[name], want)
	}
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
		for _, kind := range []string{"", ".quiet"} {
			file := filepath.Join(folder, fmt.Sprint(n)+kind)
			if text, err := os.ReadFile(file); err == nil {
				files, texts = append(files, file), append(texts, string(text))
			}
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
		if err := os.Rename(file, strings.TrimSuffix(file, ".quiet")+".heard"); err != nil {
			w.t.Fatal(err)
		}
	}
}

// stands checks how many turns have begun, all with the same line, and how often
// rested was called.
func (w *world) stands(agent string, effort agents.Effort, runs, rested int) {
	w.t.Helper()
	if len(w.runs) != runs || len(w.rested) != rested {
		w.t.Fatalf("%d turns have begun and rested came %d times, not %d and %d", len(w.runs), len(w.rested), runs, rested)
	}
	line := `env -i 'HOME=/home/it'\''s me' 'USER=local' 'LOGNAME=local' 'TMPDIR=/its/tmp/' 'CORE_HOME=` + w.home +
		`' 'PATH=/its folder:/bin' 'CORE_AGENT=` + agent + `' 'FREEHAND_HOME=` + w.home +
		`/agents' 'CLAUDE_CODE_PROMPT_CACHE_TTL=5m' 'core-freehand' 'claude-gpt-6-3-astra' '` + string(effort) + `'`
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
				w.stands(builder, "high", 1, 0)
				if r := w.look(builder); !r.AtWork || r.Waiting || r.Role != "builder" || r.Effort != "high" || r.Project != project {
					t.Errorf("with its order in front it stands so: %+v", r)
				}
				w.begins(builder, "text of role builder\ntext of every role\n\nthe order")

				w.tell(builder, "just before the end")
				if r := w.look(builder); !r.AtWork || !r.Waiting {
					t.Errorf("at work, and a message is not heard: %+v", r)
				}
				w.stands(builder, "high", 1, 0)
				w.end(number.Good, exchanged)
				w.stands(builder, "high", 2, 0)

				w.hear(builder, "just before the end")
				w.end(number.Good, exchanged)
				w.stands(builder, "high", 2, 1)
				if r := w.look(builder); r.AtWork || r.Waiting || r.Ended != "last words" {
					t.Errorf("at rest: %+v", r)
				}
				w.act(func(a *storage.Act) { // the same end once more, by both ways
					w.door.Start(a)
					w.door.Changed(a, w.runs[1].n)
				})
				w.stands(builder, "high", 2, 1)
			})
		})
	}
}

// Without this a turn that broke off is silence, or is begun for ever.
func TestTurnThatBrokeOffIsBegunAgainOnce(t *testing.T) {
	for _, effort := range []agents.Effort{"medium", "high", "xhigh"} {
		t.Run(string(effort), func(t *testing.T) {
			inWorld(t, func(w *world) {
				var builder string
				w.act(func(a *storage.Act) { builder = w.door.Tell(a, project, "", "builder", "the order", effort) })
				w.begins(builder, "text of role builder\ntext of every role\n\nthe order")
				w.tell(builder, "second")
				w.end(number.Bad, true)
				w.stands(builder, effort, 2, 0)

				w.end(number.Bad, false)
				time.Sleep(time.Hour)
				w.stands(builder, effort, 2, 1)
				if r := w.look(builder); r.AtWork || !r.Waiting || r.Effort != effort {
					t.Errorf("after two breaks at %s: %+v", effort, r)
				}

				w.tell(builder, "third")
				w.stands(builder, effort, 3, 1)
				w.end(number.Bad, false)
				w.stands(builder, effort, 4, 1)
				w.end(number.Good, false) // it counts anew; the next begins for the messages
				w.stands(builder, effort, 5, 1)
				w.end(number.Bad, false)
				w.stands(builder, effort, 6, 1)
				w.hear(builder, "second", "third")
			})
		})
	}
}

// Opening the wrong folder to a turn or window could expose the previous conversation.
func TestTurnAndWindowGetTheBox(t *testing.T) {
	inWorld(t, func(w *world) {
		w.boxed = true
		home := filepath.Join(w.home, "agents/sessions/2")
		for _, role := range lasting {
			before := len(w.runs)
			agent := w.tell(role, "a message")
			want := 1
			if role == "manager" {
				w.act(func(a *storage.Act) { w.door.Talk(a, project, role) })
				want++
			}
			if got := len(w.runs) - before; got != want {
				t.Fatalf("%s: %d runs, not %d", role, got, want)
			}
			box := `CORE_BOX=["in the box of","` + project + " " + agent + `","` + home + "/sessions/" + agent + `"]`
			for _, r := range w.runs[before:] {
				for _, word := range []string{box, "FREEHAND_HOME=" + home, "claude-gpt-6-3-astra"} {
					if strings.Count(r.line, word) != 1 {
						t.Errorf("expected %s once in:\n%s", word, r.line)
					}
				}
			}
		}
	})
}

// Without this there could be two architects, or one missing the files of its first
// order, and nobody would notice.
func TestOneArchitectButADesignerForEachOrder(t *testing.T) {
	inWorld(t, func(w *world) {
		w.texts["role architect"] = documents.Text{Text: "architect\n## Files\nshared"}
		w.texts["shared"] = documents.Text{Text: "for the role"}
		w.texts["sample"] = documents.Text{Text: "for the order"}
		const rest = "\r\n## Files\nshared\nsample\nnotes.md\nsample\nnotes.md\n\nEND🔥\n" + agents.EndOfMessage
		const order = "first café \uFFFD\uFFFD" + rest
		const shared = "\n\n<file path=\"shared\">\nfor the role\n</file>"
		const sample = "\n\n<file path=\"sample\">\nfor the order\n</file>"
		both := func(role string) (first, second string) {
			w.act(func(a *storage.Act) {
				first = w.door.Tell(a, project, "", role, "first café \x80\x80"+rest, "")
				second = w.door.Tell(a, project, "", role, "second", "")
			})
			return first, second
		}
		w.paused = []string{project} // no turn begins
		architect, same := both("architect")
		later := w.tell("architect", order)
		if !w.look(architect).AtWork {
			t.Error("its turn is still to come, and it counts as at rest")
		}
		w.act(func(*storage.Act) { w.paused = nil }) // in an act, because the loop reads it in one
		time.Sleep(time.Second)
		synctest.Wait()
		atWork := w.tell("architect", "fourth")
		if architect == "" || same != architect || later != architect || atWork != architect || len(w.runs) != 1 {
			t.Errorf("four orders reached %q, %q, %q and %q in %d turns", architect, same, later, atWork, len(w.runs))
		}
		if line := w.runs[0].line; !strings.Contains(line, " 'CORE_SHORTEN_AT=400000' ") {
			t.Errorf("its conversation would grow until the model's window is full: %s", line)
		}
		w.begins(architect, "architect\ntext of every role\n## Files\nshared"+shared)
		mail, _ := w.inbox(architect)
		w.indexed(mail[0], "shared", order, shared)
		w.indexed(mail[0], "sample", order+shared, sample)
		paths, err := os.ReadFile(mail[0] + ".files")
		if err != nil {
			w.t.Fatal(err)
		}
		if string(paths) != "notes.md" {
			t.Errorf("the first order sends the turn to read %q, not just notes.md", paths)
		}
		w.hear(architect, order+shared+sample, "second", order, "fourth")

		var elsewhere string
		w.act(func(a *storage.Act) { elsewhere = w.door.Tell(a, "/projects/b.git", "", "architect", "first", "") })
		if elsewhere == architect {
			t.Error("two projects have the same architect")
		}
		if one, two := both("designer"); one == "" || one == two {
			t.Errorf("two orders reached the designers %q and %q", one, two)
		}

		w.act(func(*storage.Act) { // a role that the project has written
			w.texts["role optimizer"] = documents.Text{Text: "its own text\n\n## Files\na.md\n"}
		})
		w.begins(w.tell("optimizer", "the order"), "its own text\n\ntext of every role\n## Files\na.md\n\n\nthe order")
	})
}

// Without this the person asks something in a pause and gets no answer, an agent works
// on in it, or another project stands still with it, and nobody notices.
func TestInAPauseOnlyThePersonsWordBeginsATurnOfTheManager(t *testing.T) {
	inWorld(t, func(w *world) {
		begun := func(want int, when string) {
			t.Helper()
			time.Sleep(time.Minute)
			synctest.Wait()
			if len(w.runs) != want {
				t.Fatalf("%s: %d turns have begun, not %d", when, len(w.runs), want)
			}
		}
		w.paused = []string{project}
		architect := w.say("person", "architect", "the person to another")
		manager := w.say("coordinator-9", "manager", "an agent")
		w.tell("manager", "the program")
		begun(0, "the person has said nothing to the manager")

		w.say("person", "manager", "the person")
		begun(1, "the person has said something to the manager")
		w.hear(manager, "an agent", "the program", "the person")
		w.say("coordinator-9", "manager", "an agent again")
		w.end(number.Good, false)
		begun(1, "the turn has ended, and only an agent's message waits")

		w.say("person", "manager", "in the window")
		begun(2, "the person has said something again")
		w.end(number.Bad, false)
		w.end(number.Bad, false)
		begun(3, "two turns have broken off")
		w.hear(manager, "an agent again", "in the window") // he hears it there, with no turn
		w.say("coordinator-9", "manager", "the last")
		begun(3, "what the person said is heard, and an agent's message waits")
		w.act(func(a *storage.Act) { w.door.Tell(a, "/projects/b.git", "", "architect", "in another project", "") })
		begun(4, "an agent of a project that is not paused has come after those that wait")

		w.act(func(*storage.Act) { w.paused = nil }) // in an act, because the loop reads it in one
		begun(6, "after the pause")
		w.hear(manager, "the last")
		w.hear(architect, "the person to another")
	})
}

// Without this the manager works by words that the person has changed, and nobody
// notices.
func TestManagerHearsOfEachEditOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		edit := func(name, by string) { // in an act, because the loop reads it in one
			w.act(func(*storage.Act) {
				n := w.texts[name].Version + 1
				w.texts[name] = documents.Text{Text: fmt.Sprintf("%s %d", name, n), Version: n, By: by, At: time.Now()}
			})
		}
		second := func() { time.Sleep(time.Second); synctest.Wait() }
		notice := func(called string) string {
			return "[Message from GUI 2, not from an agent or the user]\nThe " + called + " was edited at " +
				time.Now().Local().Format("15:04") + ". You have not read the latest version."
		}
		var manager string
		begins := func(charter, work int) {
			t.Helper()
			const role = "text of role manager\ntext of every role\n## Files\ncharter"
			c := fmt.Sprintf("\n\ncharter, version %d\ncharter %[1]d", charter)
			list := fmt.Sprintf("\n\ncurrent work, version %d\ncurrent work %[1]d", work)
			w.indexed(w.frontPath(manager), "charter", role, c)
			w.indexed(w.frontPath(manager), "current work", role+c, list)
			w.begins(manager, role+c+list)
		}
		stands := func(runs, rested int) {
			t.Helper()
			if len(w.runs) != runs || len(w.rested) != rested || w.look(manager).Waiting {
				t.Fatalf("%d turns, rested %d times, not %d and %d, or a notice counts as waiting: %+v",
					len(w.runs), len(w.rested), runs, rested, w.look(manager))
			}
		}

		w.texts["role manager"] = documents.Text{Text: "text of role manager\n## Files\ncharter"}
		edit("charter", "")
		edit("current work", "")
		manager = w.tell("manager", "first")
		begins(1, 1)
		if line := w.runs[0].line; !strings.Contains(line, " 'CORE_WINDOW=1' ") {
			t.Errorf("a turn has other tools than the window, and each change between them reads the whole conversation anew: %s", line)
		}
		w.hear(manager, "first")

		first := notice("charter")
		edit("charter", "")
		second()
		time.Sleep(time.Hour)
		edit("charter", "coordinator-9")
		second()
		begins(3, 1)
		stands(1, 0)
		w.end(number.Good, false)
		second()
		stands(1, 1) // at rest, though the notice is not heard

		work := notice("current work list")
		edit("current work", "")
		second()
		begins(3, 2)
		stands(1, 1)
		w.hear(manager, first, work)

		edit("charter", manager)
		second()
		begins(4, 2)
		w.hear(manager)

		w.tell(manager, "second")
		w.hear(manager, "second")
		w.store.Close() // no second may pass from here on: the old program would go on in it
		text := w.texts["charter"]
		text.Version, text.Text, text.By, text.At = 5, "charter 5", "", time.Now()
		w.texts["charter"] = text
		w.open()
		w.act(w.door.Start)
		w.act(w.door.Start)
		begins(5, 2)
		stands(2, 1)
		w.hear(manager, notice("charter"))
		w.act(w.door.Start)
		w.hear(manager)
	})
}

// Without this a lasting agent works for days by a text of its role that no longer counts,
// and nobody notices.
func TestLastingAgentHearsANewTextOfItsRoleOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		second := func() { time.Sleep(time.Second); synctest.Wait() }
		write := func(name, text string, version int) { // in an act, because the loop reads it in one
			w.act(func(*storage.Act) { w.texts[name] = documents.Text{Text: text, Version: version} })
			second()
		}
		exchange := func(role string) { // as a program that comes with this text
			w.act(func(a *storage.Act) {
				w.texts["role architect"] = documents.Text{Text: role}
				w.door.Start(a)
			})
			second()
		}
		changed := func(text string) string {
			return "[Message from GUI 2, not from an agent or the user]\nThe text of your role has changed. From now on " +
				"this one counts, in place of the one that you began with:\n" + text
		}
		architect, builder := w.tell("architect", "first"), w.tell("builder", "the order")
		w.hear(architect, "first")

		exchange("shipped")
		w.begins(architect, "shipped\ntext of every role")
		w.hear(architect, changed("shipped\ntext of every role"))
		exchange("shipped")
		w.hear(architect)

		write("role architect", "written 1", 1)
		write("role builder", "written 1", 1)
		w.hear(architect, changed("written 1\ntext of every role"))
		w.runs[0].Is = number.Good
		w.act(func(a *storage.Act) { w.door.Changed(a, w.runs[0].n) })

		// The versions trade places between looks when the project restores the shipped role.
		w.act(func(*storage.Act) {
			w.texts["role architect"] = documents.Text{Text: "shipped"}
			w.texts["every role"] = documents.Text{Text: "for everyone", Version: 1}
		})
		second()
		w.begins(architect, "shipped\nfor everyone")
		w.hear(architect, changed("shipped\nfor everyone"))
		exchange("shipped")
		w.hear(architect)

		write("role architect", "written 2", 2)
		write("every role", "for all", 2)
		w.begins(architect, "written 2\nfor all")
		w.begins(builder, "text of role builder\ntext of every role\n\nthe order")
		time.Sleep(time.Minute)
		if r := w.look(architect); len(w.runs) != 2 || r.AtWork || r.Waiting {
			t.Errorf("a new text of its role began a turn, or counts as waiting: %d turns, %+v", len(w.runs), r)
		}
		w.hear(architect, changed("written 2\nfor all"))
		w.hear(builder)
		second()
		w.hear(architect)

		w.act(func(a *storage.Act) { // as a version that kept no mark writes the record
			records := storage.Of[map[string]any]("agents", "agent")
			record, _ := records.Get(a, architect)
			delete(record, "Told")
			delete(record, "Generation")
			record["Said"] = "private last answer"
			records.Put(a, architect, record)
		})
		exchange("unmarked")
		if r := w.look(architect); r.Ended != "" {
			t.Error("the previous agent's last answer could go into an order")
		}
		w.begins(architect, "unmarked\nfor all")
		w.hear(architect)
		exchange("marked")
		w.hear(architect, changed("marked\nfor all"))
	})
}

// Without this everybody waits for the login, and the person hears of it from nobody.
func TestPersonHearsThatTheLoginIsGone(t *testing.T) {
	inWorld(t, func(w *world) {
		file := filepath.Join(w.home, "agents/no-login")
		minutes := func(n, want int) { // of the test's clock, in the middle between two looks
			t.Helper()
			w.alarms = nil
			time.Sleep(time.Duration(n) * time.Minute)
			synctest.Wait()
			words := "GUI 2's Claude login has run out, and its agents are waiting. Tell Claude Code to sign GUI 2 in again."
			if !slices.Equal(w.alarms, slices.Repeat([]string{words}, want)) {
				t.Errorf("in %d minutes the person is told %q, not %d times the approved words", n, w.alarms, want)
			}
		}
		w.paused = []string{project} // and there is no agent
		w.act(w.door.Start)
		time.Sleep(30 * time.Second)
		minutes(5, 0)
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		refused := func() { // the file system has a clock of its own
			t.Helper()
			if err := os.Chtimes(file, time.Now(), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		refused()
		minutes(1, 1)
		refused()
		minutes(5, 2) // after 30 and 90 seconds, and then it is old
	})
}
