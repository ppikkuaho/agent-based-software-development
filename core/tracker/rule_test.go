package tracker_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"core/agents"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker"
	"core/tracker/internal/waiting"
)

const project = "/projects/a.git"

// world stands in for Agents and for whatever has a number and is no item. With
// restarts, the records are closed and opened before every step.
type world struct {
	agents.Door
	*testing.T
	restarts bool
	folder   string
	store    *storage.Store
	tracker  tracker.Door
	told     []string // since the last step
	begun    map[string]int
	ended    string // what every agent said last
	texts    map[string]documents.Text
	states   map[number.N]number.State
}

// itsDocuments stands in for Documents, which has a Look of its own.
type itsDocuments struct {
	documents.Door
	w *world
}

func (w *world) Tell(_ *storage.Act, _, who, text string) string {
	if !strings.Contains(who, "-") { // a role
		if who != "coordinator" || w.begun[who] == 0 {
			w.begun[who]++
		}
		who = fmt.Sprintf("%s-%d", who, w.begun[who])
	}
	w.told = append(w.told, who+" hears: "+text)
	return who
}

func (d itsDocuments) Read(_ *storage.Act, _, name string, _ int) (documents.Text, bool) {
	text, ok := d.w.texts[name]
	return text, ok
}

func (d itsDocuments) Write(_ *storage.Act, _, name, text, by string, seen int) (int, error) {
	d.w.texts[name] = documents.Text{Text: text, By: by, Version: seen + 1}
	return seen + 1, nil
}

func (w *world) Look(_ *storage.Act, agent string) (agents.Report, bool) {
	role, _, ok := strings.Cut(agent, "-")
	return agents.Report{Project: project, Role: role, Ended: w.ended}, ok
}

func (w *world) state(a *storage.Act, n number.N) (number.State, bool) {
	if item, ok := w.tracker.Look(a, n); ok {
		return item.State, true
	}
	state, ok := w.states[n]
	return state, ok
}

func (w *world) open() {
	w.Helper()
	var err error
	if w.store, err = storage.Open(w.folder); err != nil {
		w.Fatal(err)
	}
	w.tracker = tracker.New(w.store, w, itsDocuments{w: w}, w.state, nil, nil)
}

// step does one act and compares all that agents hear in it.
func (w *world) step(do func(a *storage.Act), want ...string) {
	w.Helper()
	if w.restarts {
		w.store.Close()
		w.open()
	}
	w.told = nil
	w.store.Act(func(a *storage.Act) error { do(a); return nil })
	if !slices.Equal(w.told, want) {
		w.Fatalf("told\n%q\nnot\n%q", w.told, want)
	}
}

// change gives the number of a new change or run, which is open.
func (w *world) change() (n number.N) {
	w.Helper()
	w.step(func(a *storage.Act) { n = a.Number(); w.states[n] = number.State{} })
	return n
}

func (w *world) end(n number.N, is number.Is, why string, want ...string) {
	w.Helper()
	w.step(func(a *storage.Act) {
		w.states[n] = number.State{Is: is, Why: why}
		w.tracker.Changed(a, n)
	}, want...)
}

// order opens an item. In what is to be heard, # is its number.
func (w *world) order(by, to, text string, after []number.N, want ...string) (n number.N) {
	w.Helper()
	w.step(func(a *storage.Act) {
		n = w.tracker.Open(a, project, by, to, text, tracker.After{Numbers: after})
		for i := range want {
			want[i] = strings.ReplaceAll(want[i], "#", fmt.Sprint(n))
		}
	}, want...)
	return n
}

func (w *world) pass(item number.N, by, to, text string, after []number.N, want ...string) {
	w.Helper()
	w.step(func(a *storage.Act) {
		if err := w.tracker.Pass(a, item, by, to, text, tracker.After{Numbers: after}); err != nil {
			w.Errorf("Pass of %d by %s: %v", item, by, err)
		}
	}, want...)
}

func (w *world) rested(agent string, want ...string) {
	w.Helper()
	w.step(func(a *storage.Act) { w.tracker.Rested(a, agent) }, want...)
}

func (w *world) item(n number.N) (item tracker.Item) {
	w.Helper()
	w.step(func(a *storage.Act) { item, _ = w.tracker.Look(a, n) })
	return item
}

func bothWays(t *testing.T, do func(w *world)) {
	for name, restarts := range map[string]bool{"straight": false, "with restarts": true} {
		t.Run(name, func(t *testing.T) {
			w := &world{T: t, restarts: restarts, folder: t.TempDir(), begun: map[string]int{},
				texts: map[string]documents.Text{}, states: map[number.N]number.State{}}
			w.open()
			defer func() { w.store.Close() }()
			do(w)
		})
	}
}

// An order gets to main, through a second hand-in and a conflict, and what waits
// for it begins once.
func TestAnOrderReachesMain(t *testing.T) {
	bothWays(t, func(w *world) {
		first := w.order("planner-1", "builder", "build it", nil, "builder-1 hears: # from planner-1\n\nbuild it")
		second := w.order("planner-1", "builder", "build on it", []number.N{first})

		mistaken, conflicting, right := w.change(), w.change(), w.change()
		w.pass(first, "builder-1", "done", "", []number.N{mistaken})
		w.pass(first, "builder-1", "done", "", []number.N{conflicting})
		w.end(mistaken, number.Bad, "red")
		w.end(conflicting, number.Bad, "conflict in a.go",
			fmt.Sprintf("builder-1 hears: %d from builder-1\n\nbuild it\n\n%d: conflict in a.go", first, conflicting))
		w.pass(first, "builder-1", "done", "", []number.N{right})
		w.end(right, number.Good, "",
			fmt.Sprintf("builder-2 hears: %d from planner-1\n\nbuild on it", second))
		w.end(right, number.Good, "")
		if is := w.item(first).State.Is; is != number.Good {
			t.Errorf("the order on main is %v", is)
		}
	})
}

// A stage does not stand still unnoticed when one of its orders is dropped.
func TestAStageOutlivesADroppedOrder(t *testing.T) {
	bothWays(t, func(w *world) {
		kept := w.order("planner-1", "builder", "one", nil, "builder-1 hears: # from planner-1\n\none")
		dropped := w.order("planner-1", "builder", "two", nil, "builder-2 hears: # from planner-1\n\ntwo")
		test := w.order("coordinator-1", "tester", "test", []number.N{kept, dropped})
		review := w.order("coordinator-1", "reviewer", "review", []number.N{kept, dropped})
		acceptance := w.order("coordinator-1", "coordinator", "accept", []number.N{test, review})

		w.pass(dropped, "planner-1", "dropped", "new design", nil,
			fmt.Sprintf("coordinator-1 hears: %d from coordinator-1\n\ntest\n\n%d: new design", test, dropped),
			fmt.Sprintf("coordinator-1 hears: %d from coordinator-1\n\nreview\n\n%d: new design", review, dropped),
			fmt.Sprintf("builder-2 hears: Ticket %d was taken from you: “new design”. Nothing more is needed on it.", dropped))
		instead := w.order("planner-1", "builder", "three", nil, "builder-3 hears: # from planner-1\n\nthree")
		w.pass(test, "coordinator-1", "tester", "", []number.N{kept, instead})
		w.pass(review, "coordinator-1", "reviewer", "", []number.N{kept, instead})
		w.pass(kept, "builder-1", "done", "", nil)
		w.pass(instead, "builder-3", "done", "", nil,
			fmt.Sprintf("tester-1 hears: %d from coordinator-1\n\ntest", test),
			fmt.Sprintf("reviewer-1 hears: %d from coordinator-1\n\nreview", review))
		w.pass(test, "tester-1", "done", "", nil)
		w.pass(review, "reviewer-1", "done", "", nil,
			fmt.Sprintf("coordinator-1 hears: %d from coordinator-1\n\naccept", acceptance))
	})
}

// No work stays with an agent that has stopped, and nobody is woken for ever.
func TestAnAgentThatStopsIsRemindedOnce(t *testing.T) {
	bothWays(t, func(w *world) {
		item := w.order("planner-1", "builder", "build it", nil, "builder-1 hears: # from planner-1\n\nbuild it")
		run := w.change()
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "builder-1", "the run has ended", tracker.After{Numbers: []number.N{run}})
		})
		w.rested("builder-1")
		w.end(run, number.Good, "", "builder-1 hears: the run has ended")

		reminder := fmt.Sprintf(" hears: You stopped, and your assignment is still open: %d. If you need an answer first, "+
			"ask with core tell. If you cannot go on, tell the coordinator why.", item)
		w.rested("builder-1", "builder-1"+reminder)
		w.ended = "I give up."
		w.rested("builder-1", fmt.Sprintf("coordinator-1 hears: %d from builder-1\n\nbuild it\n\nbuilder-1: "+
			"The agent on %d stopped again before it was finished. Nobody else has been started.\n\nI give up.", item, item))
		w.rested("builder-1")

		w.rested("coordinator-1", "coordinator-1"+reminder)
		w.rested("coordinator-1")
		w.rested("coordinator-1")
		if with := w.item(item).With; with != "coordinator-1" {
			t.Errorf("the item is with %s", with)
		}
	})
}

// A promise for a time is kept once, not while a number is still open, and also
// when the time passes while the program is closed. The clock itself never comes
// due here, because all times are an hour or more away: Start does the same.
func TestAPromiseForATimeIsKeptOnce(t *testing.T) {
	defer func() { waiting.Now = time.Now }()
	bothWays(t, func(w *world) {
		nine := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
		clock := func(now time.Time, want ...string) {
			t.Helper()
			waiting.Now = func() time.Time { return now }
			w.step(func(a *storage.Act) { w.tracker.Start(a) }, want...)
		}
		open := func(text string, at time.Time, numbers ...number.N) (n number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				n = w.tracker.Open(a, project, "planner-1", "tester-1", text, tracker.After{Numbers: numbers, Time: at})
			})
			return n
		}
		waits := func(item number.N, at time.Time, numbers ...number.N) {
			t.Helper()
			if after := w.item(item).After; !after.Time.Equal(at) || !slices.Equal(after.Numbers, numbers) {
				t.Errorf("%d waits for %v, not for %v and %v", item, after, numbers, at)
			}
		}

		clock(nine.Add(-12 * time.Hour))
		early, late, bad := w.change(), w.change(), w.change()
		alone, first := open("only the time", nine), open("the number first", nine, early)
		last, back := open("the number last", nine, late), open("a bad number", nine, bad)
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "builder-1", "it is nine", tracker.After{Time: nine})
		})
		w.end(early, number.Good, "")
		w.end(bad, number.Bad, "red",
			fmt.Sprintf("planner-1 hears: %d from planner-1\n\na bad number\n\n%d: red", back, bad))
		clock(nine.Add(-time.Hour))
		w.rested("tester-1") // has nothing yet
		waits(alone, nine)
		waits(first, nine)
		waits(last, nine, late)

		clock(nine,
			fmt.Sprintf("tester-1 hears: %d from planner-1\n\nonly the time", alone),
			fmt.Sprintf("tester-1 hears: %d from planner-1\n\nthe number first", first),
			"builder-1 hears: it is nine")
		clock(nine.Add(time.Hour))
		waits(alone, time.Time{})
		waits(last, time.Time{}, late)
		w.end(late, number.Good, "", fmt.Sprintf("tester-1 hears: %d from planner-1\n\nthe number last", last))
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "builder-1", "it was nine", tracker.After{Time: nine})
		}, "builder-1 hears: it was nine")
		clock(nine.Add(2 * time.Hour))
	})
}
