package tracker_test

import (
	"fmt"
	"reflect"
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

const project, elsewhere = "/projects/a.git", "/projects/b.git"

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
	by       string   // who said the last of it
	begun    map[string]int
	efforts  map[string]agents.Effort
	ended    string // what every agent said last
	atWork   bool   // whether every agent has a turn; one that was told in this step is about to
	texts    map[string]documents.Text
	states   map[number.N]number.State
	news     tracker.Change
	isChange bool // whether what has news is a change
}

// itsDocuments stands in for Documents, which has a Look of its own.
type itsDocuments struct {
	documents.Door
	w *world
}

func (w *world) Tell(_ *storage.Act, in, by, who, text string, effort agents.Effort) string {
	if !strings.Contains(who, "-") && in == elsewhere {
		who += "-elsewhere"
	}
	if !strings.Contains(who, "-") { // a role
		if who != "coordinator" && who != "manager" || w.begun[who] == 0 {
			w.begun[who]++
		}
		name := fmt.Sprintf("%s-%d", who, w.begun[who])
		if who == "builder" {
			w.efforts[name] = effort
		}
		who = name
	}
	w.told, w.by = append(w.told, who+" hears: "+text), by
	return who
}

// Knows: nobody is called bilder, and only the project elsewhere has the role painter.
func (w *world) Knows(_ *storage.Act, in, who string) bool {
	return who != "bilder" && (who != "painter" || in == elsewhere)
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
	number := strings.LastIndex(agent, "-") // a role can have a hyphen too
	if number < 0 {
		return agents.Report{}, false
	}
	told := slices.ContainsFunc(w.told, func(s string) bool { return strings.HasPrefix(s, agent+" hears: ") })
	report := agents.Report{Project: project, Role: agent[:number], Ended: w.ended, AtWork: w.atWork || told}
	if report.Role == "builder" {
		report.Effort = "high"
		if effort, ok := w.efforts[agent]; ok {
			report.Effort = effort
		}
	}
	if agent[number:] == "-elsewhere" {
		report.Project = elsewhere
	}
	return report, true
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
	w.tracker = tracker.New(w.store, w, itsDocuments{w: w}, w.state,
		func(*storage.Act, number.N) (tracker.Change, bool) { return w.news, w.isChange })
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
		to, effort, _ := strings.Cut(to, " ")
		var err error
		if n, err = w.tracker.Open(a, project, by, to, text, tracker.After{Numbers: after}, agents.Effort(effort)); err != nil {
			w.Error(err)
		}
		for i := range want {
			want[i] = strings.ReplaceAll(want[i], "#", fmt.Sprint(n))
		}
	}, want...)
	return n
}

func (w *world) setOrders(n int, want ...string) {
	w.Helper()
	w.step(func(a *storage.Act) {
		if err := w.tracker.SetOrders(a, project, n); err != nil {
			w.Error(err)
		}
	}, want...)
}

func (w *world) pass(item number.N, by, to, text string, after []number.N, want ...string) {
	w.Helper()
	w.step(func(a *storage.Act) {
		to, effort, _ := strings.Cut(to, " ")
		if err := w.tracker.Pass(a, item, by, to, text, tracker.After{Numbers: after}, agents.Effort(effort)); err != nil {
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
			w := &world{T: t, restarts: restarts, folder: t.TempDir(), begun: map[string]int{}, efforts: map[string]agents.Effort{},
				texts: map[string]documents.Text{}, states: map[number.N]number.State{}}
			w.open()
			defer func() { w.store.Close() }()
			do(w)
		})
	}
}

// An order that was taken back does not get to main, and none is lost to a slip in
// another project: only those who may move an item can, and a refusal changes nothing.
func TestOnlyWhoMayMovesAnItem(t *testing.T) {
	bothWays(t, func(w *world) {
		refused := func(item number.N, by, want string) {
			t.Helper()
			w.step(func(a *storage.Act) {
				before, _ := w.tracker.Look(a, item)
				for what, err := range map[string]error{
					"Pass":   w.tracker.Pass(a, item, by, "done", "report", tracker.After{}, ""),
					"Change": w.tracker.Change(a, item, by, "other"),
				} {
					if err == nil || err.Error() != want {
						t.Errorf("%s of %d by %s gave %v, not %q", what, item, by, err, want)
					}
				}
				if after, _ := w.tracker.Look(a, item); !reflect.DeepEqual(before, after) {
					t.Errorf("a refusal to %s changed %+v to %+v", by, before, after)
				}
			})
		}

		gone := w.order("planner-1", "builder", "order", nil, "builder-1 hears: # from planner-1, builder: high\n\norder")
		w.pass(gone, "planner-1", "dropped", "not needed", nil,
			fmt.Sprintf("builder-1 hears: Ticket %d was taken from you: “not needed”. Nothing more is needed on it.", gone))
		refused(gone, "builder-1", fmt.Sprintf("%d is dropped: not needed", gone))
		refused(gone, "planner-1", fmt.Sprintf("%d is dropped: not needed", gone))
		refused(99, "planner-1", "There is no item 99.")

		item := w.order("planner-1", "builder-2", "order", nil, "builder-2 hears: # from planner-1, builder: high\n\norder")
		refused(item, "builder-1", fmt.Sprintf("%d is with builder-2", item))
		refused(item, "manager", fmt.Sprintf("%d is with builder-2", item)) // a role is nobody
		for _, role := range []string{"coordinator", "manager", "qa-lead"} {
			refused(item, role+"-elsewhere", fmt.Sprintf("%d is with builder-2, in the project %s", item, project))
		}
		w.pass(item, "person", "builder-elsewhere", "", nil,
			fmt.Sprintf("builder-elsewhere hears: %d from person, opened by planner-1, builder: high\n\norder", item),
			fmt.Sprintf("builder-2 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", item))
		w.pass(item, "builder-elsewhere", "builder-2", "", nil, // whoever has it, wherever he belongs
			fmt.Sprintf("builder-2 hears: %d from builder-elsewhere, opened by planner-1, builder: high\n\norder", item))

		first, second := w.change(), w.change()
		w.pass(item, "builder-2", "reviewer-1", "", []number.N{first})
		refused(item, "reviewer-1", fmt.Sprintf("%d is with reviewer-1, from builder-2", item)) // gets it only then
		w.pass(item, "builder-2", "done", "", []number.N{second})
		w.end(first, number.Bad, "conflict")
		if now := w.item(item); now.State.Is != number.Open || !slices.Equal(now.After.Numbers, []number.N{second}) {
			t.Errorf("passed on again, the item does not wait only for %d: %+v", second, now)
		}
		w.end(second, number.Good, "")
		refused(item, "builder-2", fmt.Sprintf("%d is done", item))
		refused(item, "planner-1", fmt.Sprintf("%d is done", item))
	})
}

// Nothing lies unnoticed with a name that nobody has, also if only the project of the caller
// has it and not that of the item. A refusal changes nothing.
func TestNobodyIsGivenAnything(t *testing.T) {
	bothWays(t, func(w *world) {
		item := w.order("planner-1", "builder", "order", nil, "builder-1 hears: # from planner-1, builder: high\n\norder")
		w.pass(item, "builder-1", "builder-elsewhere", "", nil,
			fmt.Sprintf("builder-elsewhere hears: %d from builder-1, opened by planner-1, builder: high\n\norder", item))
		look := tracker.Automation{Project: project, Name: "look", To: "tester", Text: "Look at it.", When: tracker.When{Changes: 3}}
		w.step(func(a *storage.Act) {
			if err := w.tracker.Whenever(a, look); err != nil {
				t.Error(err)
			}
		})
		for _, who := range []string{"bilder", "painter"} {
			w.step(func(a *storage.Act) {
				items, automations := w.tracker.List(a, project), w.tracker.Automations(a, project)
				_, opened := w.tracker.Open(a, project, "builder-elsewhere", who, "order", tracker.After{}, "")
				misspelled := look
				misspelled.To = who
				for what, err := range map[string]error{
					"Open":     opened,
					"Pass":     w.tracker.Pass(a, item, "builder-elsewhere", who, "report", tracker.After{}, ""),
					"Whenever": w.tracker.Whenever(a, misspelled),
				} {
					if err != tracker.Nobody(who) || err.Error() != "Nobody is called "+who+" here. Nothing was done." {
						t.Errorf("%s to %s gave %v", what, who, err)
					}
				}
				if now := w.tracker.List(a, project); !reflect.DeepEqual(now, items) {
					t.Errorf("the refusals of %s changed %+v to %+v", who, items, now)
				}
				if now := w.tracker.Automations(a, project); !reflect.DeepEqual(now, automations) {
					t.Errorf("the refusals of %s changed %+v to %+v", who, automations, now)
				}
			})
		}

		var theirs number.N
		w.step(func(a *storage.Act) {
			theirs, _ = w.tracker.Open(a, elsewhere, "person", "builder-1", "order", tracker.After{}, "")
		}, fmt.Sprintf("builder-1 hears: %d from person, builder: high\n\norder", item+1))
		w.pass(theirs, "builder-1", "painter", "", nil,
			fmt.Sprintf("painter-elsewhere hears: %d from builder-1, opened by person, builder: high\n\norder", theirs))
	})
}

// An order gets to main, through a second hand-in and a conflict, and what waits
// for it begins once.
func TestAnOrderReachesMain(t *testing.T) {
	bothWays(t, func(w *world) {
		first := w.order("planner-1", "builder medium", "build it", nil, "builder-1 hears: # from planner-1, builder: medium\n\nbuild it")
		mistaken, conflicting, right := w.change(), w.change(), w.change()
		second := w.order("planner-1", "builder xhigh", "build on it", []number.N{mistaken})
		third := w.order("planner-1", "builder medium", "check it", []number.N{mistaken})

		// Only an explicit builder is a fresh choice when replacing the wait.
		w.pass(second, "planner-1", "", "", []number.N{first})
		w.pass(third, "planner-1", "builder", "", []number.N{first})
		if i := w.item(second); i.Effort != "xhigh" || !slices.Equal(i.After.Numbers, []number.N{first}) {
			t.Errorf("changed wait: %+v", i)
		}
		w.pass(first, "builder-1", "done", "", []number.N{mistaken})
		w.pass(first, "builder-1", "done", "", []number.N{conflicting})
		if i := w.item(first); i.Effort != "medium" || i.With != "done" {
			t.Errorf("handed in: %+v", i)
		}
		w.end(mistaken, number.Bad, "red")
		w.end(conflicting, number.Bad, "conflict in a.go",
			fmt.Sprintf("builder-1 hears: %d from %d, opened by planner-1, builder: medium\n\nbuild it\n\n%[2]d: conflict in a.go", first, conflicting))
		w.pass(first, "builder-1", "done", "", []number.N{right})
		w.end(right, number.Good, "",
			fmt.Sprintf("builder-2 hears: %d from planner-1 after %d, builder: xhigh\n\nbuild on it", second, first),
			fmt.Sprintf("builder-3 hears: %d from planner-1 after %d, builder: high\n\ncheck it", third, first))
		w.end(right, number.Good, "")
		if w.efforts["builder-1"] != "medium" || w.efforts["builder-2"] != "xhigh" || w.efforts["builder-3"] != "high" {
			t.Errorf("builders started with %v", w.efforts)
		}
		if is := w.item(first).State.Is; is != number.Good {
			t.Errorf("the order on main is %v", is)
		}
	})
}

// A stage does not stand still unnoticed when one of its orders is dropped, and no
// order goes away by a slip in its number without a word to whoever opened it.
func TestAStageOutlivesADroppedOrder(t *testing.T) {
	bothWays(t, func(w *world) {
		kept := w.order("planner-1", "builder", "one", nil, "builder-1 hears: # from planner-1, builder: high\n\none")
		dropped := w.order("planner-1", "builder", "two", nil, "builder-2 hears: # from planner-1, builder: high\n\ntwo")
		test := w.order("planner-1", "tester", "test", []number.N{kept, dropped})
		review := w.order("planner-1", "reviewer", "review", []number.N{kept, dropped})
		acceptance := w.order("planner-1", "qa-lead-1", "accept", []number.N{test, review})

		old := w.order("planner-1", "builder", "follow up", []number.N{dropped})
		w.step(func(a *storage.Act) { // an order from before builder choices
			records := storage.Of[map[string]any]("tracker", "item")
			r, _ := records.Get(a, old)
			delete(r, "Effort")
			records.Put(a, old, r)
		})
		if i := w.item(old); i.Effort != "high" || i.With != "builder" {
			t.Errorf("waiting: %+v", i)
		}
		w.pass(dropped, "planner-1", "dropped", "new design", nil,
			fmt.Sprintf("planner-1 hears: %d from %d\n\ntest\n\n%[2]d: new design", test, dropped),
			fmt.Sprintf("planner-1 hears: %d from %d\n\nreview\n\n%[2]d: new design", review, dropped),
			fmt.Sprintf("planner-1 hears: %d from %d, builder: high\n\nfollow up\n\n%[2]d: new design", old, dropped),
			fmt.Sprintf("builder-2 hears: Ticket %d was taken from you: “new design”. Nothing more is needed on it.", dropped))
		if i := w.item(old); i.Effort != "high" || i.With != "planner-1" {
			t.Errorf("returned: %+v", i)
		}
		instead := w.order("planner-1", "builder", "three", nil, "builder-3 hears: # from planner-1, builder: high\n\nthree")
		w.pass(test, "planner-1", "tester", "", []number.N{kept, instead})
		w.pass(review, "planner-1", "reviewer", "", []number.N{kept, instead})
		w.pass(kept, "builder-1", "done", "", nil)
		w.pass(instead, "builder-3", "done", "", nil,
			fmt.Sprintf("tester-1 hears: %d from planner-1 after %d %d\n\ntest\n\n%d: new design", test, kept, instead, dropped),
			fmt.Sprintf("reviewer-1 hears: %d from planner-1 after %d %d\n\nreview\n\n%d: new design", review, kept, instead, dropped))
		w.pass(test, "tester-1", "done", "", nil)
		w.pass(review, "reviewer-1", "done", "", nil,
			fmt.Sprintf("qa-lead-1 hears: %d from planner-1 after %d %d\n\naccept", acceptance, test, review))

		hears := func(who string, item number.N, by string) string {
			return fmt.Sprintf("%s hears: Ticket %d, which you opened, was dropped by %s: “a slip”.", who, item, by)
		}
		late := w.change()
		waiting := w.order("planner-1", "builder", "waits", []number.N{late})
		w.pass(waiting, "coordinator-1", "dropped", "a slip", nil, hears("planner-1", waiting, "coordinator-1"))
		held := w.order("planner-1", "architect-1", "held", nil, "architect-1 hears: # from planner-1\n\nheld")
		w.pass(held, "architect-1", "dropped", "a slip", nil, hears("planner-1", held, "architect-1"))
		both := w.order("planner-1", "planner-1", "his own", nil)
		w.pass(both, "coordinator-1", "dropped", "a slip", nil, hears("planner-1", both, "coordinator-1"))

		wish := w.order("person", "builder", "a wish", []number.N{late})
		w.pass(wish, "coordinator-1", "dropped", "a slip", nil, hears("manager-1", wish, "coordinator-1"))
		wish = w.order("person", "builder", "a wish", []number.N{late})
		w.pass(wish, "manager-1", "dropped", "a slip", nil)
		for _, program := range []string{"main is red", "tester"} { // an automation can have the name of a role
			item := w.order(program, "builder", "look", []number.N{late})
			w.pass(item, "coordinator-1", "dropped", "a slip", nil)
		}

		after := w.order("planner-1", "builder", "until then", []number.N{late})
		w.pass(after, "coordinator-1", "dropped", "a slip", []number.N{late})
		w.end(late, number.Good, "", hears("planner-1", after, "coordinator-1"))
		w.end(late, number.Good, "")
	})
}

// No work stays with an agent that has stopped, and nobody is woken for ever.
func TestAnAgentThatStopsIsRemindedOnce(t *testing.T) {
	bothWays(t, func(w *world) {
		item := w.order("planner-1", "builder medium", "build it", nil, "builder-1 hears: # from planner-1, builder: medium\n\nbuild it")
		run := w.change()
		w.step(func(a *storage.Act) {
			w.tracker.Wait(a, "builder-1", "the run has ended", run)
		})
		w.rested("builder-1")
		red := w.change()
		w.pass(item, "builder-1", "done", "", []number.N{red})
		text := fmt.Sprintf("build it\n\n%d: red: TestX", red)
		w.end(red, number.Bad, "red: TestX", fmt.Sprintf("builder-1 hears: %d from %d, opened by planner-1, builder: medium\n\n%s", item, red, text))
		w.end(run, number.Good, "", "builder-1 hears: the run has ended")

		reminder := fmt.Sprintf(" hears: You stopped, and your assignment is still open: %d. If you need an answer first, "+
			"ask with core tell. If you cannot go on, tell the coordinator why.", item)
		w.rested("builder-1", "builder-1"+reminder)
		w.ended = "I give up."
		again := fmt.Sprintf(" hears: The agent on %d stopped again before it was finished. Nobody else has been started.", item)
		text += "\n\nbuilder-1:\nI give up."
		w.rested("builder-1", "coordinator-1"+again,
			fmt.Sprintf("coordinator-1 hears: %d from builder-1, opened by planner-1, builder: medium\n\n%s", item, text))
		w.rested("builder-1")

		w.rested("coordinator-1", "coordinator-1"+reminder)
		w.ended = "I do not know."
		text += "\n\ncoordinator-1:\nI do not know."
		w.rested("coordinator-1", "manager-1"+again,
			fmt.Sprintf("manager-1 hears: %d from coordinator-1, opened by planner-1, builder: medium\n\n%s", item, text))
		w.rested("coordinator-1")
		w.rested("manager-1", "manager-1"+reminder)
		w.rested("manager-1")
		w.rested("manager-1")
		w.step(func(a *storage.Act) {
			if list := w.tracker.List(a, project); len(list) != 1 || list[0].With != "manager-1" || list[0].Effort != "medium" {
				t.Errorf("List does not show the item with the manager: %+v", list)
			}
		})

		w.pass(item, "coordinator-1", "builder xhigh", "", nil,
			fmt.Sprintf("manager-1 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", item),
			fmt.Sprintf("builder-2 hears: %d from coordinator-1, opened by planner-1, builder: xhigh\n\n%s", item, text))
		resume := w.change()
		w.pass(item, "builder-2", "builder-1", "", []number.N{resume})
		if i := w.item(item); i.Effort != "medium" || !i.Waits || w.efforts["builder-2"] != "xhigh" {
			t.Errorf("returning to the first builder: %+v, builders %v", i, w.efforts)
		}
		w.end(resume, number.Good, "", fmt.Sprintf(
			"builder-1 hears: %d from builder-2 after %d, opened by planner-1, builder: medium\n\n%s", item, resume, text))
		w.pass(item, "builder-1", "builder-elsewhere", "", nil,
			fmt.Sprintf("builder-elsewhere hears: %d from builder-1, opened by planner-1, builder: high\n\n%s", item, text))
		w.rested("builder-elsewhere", "builder-elsewhere"+reminder)
		w.rested("builder-elsewhere", "coordinator-1"+again, fmt.Sprintf(
			"coordinator-1 hears: %d from builder-elsewhere, opened by planner-1, builder: high\n\n%s\n\nbuilder-elsewhere:\nI do not know.", item, text))
	})
}

// A finding does not stand still unnoticed with a coordinator who waits for its
// review, and the review does not wait for one that he has put off until after it.
// Once the review waits for the finding, he cannot put it off: both would wait for ever.
func TestAWakeDoesNotExcuseAFinding(t *testing.T) {
	bothWays(t, func(w *world) {
		review := w.order("coordinator-1", "reviewer", "review", nil, "reviewer-1 hears: # from coordinator-1\n\nreview")
		finding := w.order("reviewer-1", "coordinator", "a fault", nil, "coordinator-1 hears: # from reviewer-1\n\na fault")
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "coordinator-1", "the review has ended", tracker.After{Numbers: []number.N{review}})
		})
		reminder := fmt.Sprintf(" hears: You stopped, and your assignment is still open: %d. "+
			"If you need an answer first, ask with core tell. If you cannot go on, tell the coordinator why.", finding)
		w.rested("coordinator-1", "coordinator-1"+reminder)
		w.rested("coordinator-1",
			fmt.Sprintf("manager-1 hears: The agent on %d stopped again before it was finished. Nobody else has been started.", finding),
			fmt.Sprintf("manager-1 hears: %d from coordinator-1, opened by reviewer-1\n\na fault", finding))

		w.pass(finding, "coordinator-1", "coordinator-1", "", []number.N{review},
			fmt.Sprintf("manager-1 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", finding))
		w.rested("coordinator-1")
		w.pass(review, "reviewer-1", "done", "", nil,
			"coordinator-1 hears: the review has ended",
			fmt.Sprintf("coordinator-1 hears: %d from coordinator-1 after %d, opened by reviewer-1\n\na fault", finding, review))

		review = w.order("coordinator-1", "reviewer", "review", nil, "reviewer-2 hears: # from coordinator-1\n\nreview")
		second := w.order("reviewer-2", "coordinator", "another", nil, "coordinator-1 hears: # from reviewer-2\n\nanother")
		w.pass(finding, "coordinator-1", "done", "", nil)
		w.pass(review, "reviewer-2", "done", "", nil)
		w.step(func(a *storage.Act) {
			err := w.tracker.Pass(a, second, "coordinator-1", "coordinator-1", "", tracker.After{Numbers: []number.N{review}}, "")
			if want := fmt.Sprintf("%d waits for %d", review, second); err == nil || err.Error() != want {
				t.Errorf("the pass gave %v, not %s", err, want)
			}
		})
		w.rested("coordinator-1", "coordinator-1"+strings.Replace(reminder, fmt.Sprint(finding), fmt.Sprint(second), 1))
	})
}

// Whoever waits for a test hears once that it has ended, and which one failed. If that is so
// already he is refused: he would wait for news that has come.
func TestAWakeBringsOneMessage(t *testing.T) {
	bothWays(t, func(w *world) {
		wake := func(want string, numbers ...number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				err := w.tracker.Wake(a, "builder-1", "they have ended", tracker.After{Numbers: numbers})
				if (err != nil || want != "") && fmt.Sprint(err) != want {
					t.Errorf("Wake gave %v, not %q", err, want)
				}
			})
		}
		before, one, two, red, other := w.change(), w.change(), w.change(), w.change(), w.change()
		w.end(before, number.Good, "")
		wake("", before, one, two)
		w.end(one, number.Open, "")
		w.end(one, number.Good, "")
		w.end(two, number.Good, "", "builder-1 hears: they have ended")
		w.end(two, number.Good, "")

		wake("", before, red, other)
		w.end(red, number.Bad, "exit 1", fmt.Sprintf("builder-1 hears: they have ended\n\n%d: exit 1", red))
		w.end(red, number.Bad, "exit 1")
		w.end(other, number.Bad, "exit 1")
		wake(fmt.Sprintf("%d is bad (exit 1)", red), red)

		// A reply lost after recording Wait brings the same request again. Even a
		// Wake with the same words is a separate promise, as are other Waits.
		wait := func(who, text string, run number.N) {
			w.step(func(a *storage.Act) {
				if err := w.tracker.Wait(a, who, text, run); err != nil {
					w.Fatal(err)
				}
			})
		}
		first, second := w.change(), w.change()
		wake("", first)
		wait("builder-1", "they have ended", first)
		wait("builder-2", "they have ended", first)
		wait("builder-1", "another message", first)
		wait("builder-1", "they have ended", second)
		wait("builder-1", "they have ended", first)
		w.end(first, number.Good, "",
			"builder-1 hears: they have ended",
			"builder-1 hears: they have ended",
			"builder-2 hears: they have ended",
			"builder-1 hears: another message")
		w.end(second, number.Good, "", "builder-1 hears: they have ended")
	})
}

// An agent that asks and stops keeps its item until the answer can be there, and
// no longer. If it asks again and again, it keeps the item but hears of it.
func TestAnAgentThatAsksKeepsItsItemForAWhile(t *testing.T) {
	defer func() { waiting.Now = time.Now }()
	bothWays(t, func(w *world) {
		now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
		waiting.Now = func() time.Time { return now }
		asks := func() {
			t.Helper()
			w.step(func(a *storage.Act) { w.tracker.Asked(a, "builder-1") })
		}
		later := func(minutes int, want ...string) {
			t.Helper()
			now = now.Add(time.Duration(minutes) * time.Minute)
			w.step(func(a *storage.Act) { w.tracker.Start(a) }, want...)
		}
		item := w.order("planner-1", "builder", "build it", nil, "builder-1 hears: # from planner-1, builder: high\n\nbuild it")
		reminder := fmt.Sprintf("builder-1 hears: You stopped, and your assignment is still open: %d. If you need an answer first, "+
			"ask with core tell. If you cannot go on, tell the coordinator why.", item)

		asks()
		w.rested("builder-1")
		later(14)
		w.rested("builder-1")
		if with := w.item(item).With; with != "builder-1" {
			t.Errorf("the item is with %s", with)
		}
		later(1, reminder)
		later(15)
		w.rested("builder-1",
			fmt.Sprintf("coordinator-1 hears: The agent on %d stopped again before it was finished. Nobody else has been started.", item),
			fmt.Sprintf("coordinator-1 hears: %d from builder-1, opened by planner-1, builder: high\n\nbuild it", item))

		w.pass(item, "coordinator-1", "builder-1", "", nil,
			fmt.Sprintf("builder-1 hears: %d from coordinator-1, opened by planner-1, builder: high\n\nbuild it", item))
		asks()
		later(10)
		asks()
		w.rested("builder-1")
		later(5, reminder)
		w.rested("builder-1")
		later(5)
		asks()
		w.atWork = true
		later(5)
		w.atWork = false
		w.rested("builder-1", reminder)
		later(9)
		w.rested("builder-1")
		later(1, reminder)
		w.rested("builder-1",
			fmt.Sprintf("coordinator-1 hears: The agent on %d stopped again before it was finished. Nobody else has been started.", item),
			fmt.Sprintf("coordinator-1 hears: %d from builder-1, opened by planner-1, builder: high\n\nbuild it", item))

		// The time runs out during a turn, and the item was reminded of before.
		w.pass(item, "coordinator-1", "builder-1", "", nil,
			fmt.Sprintf("builder-1 hears: %d from coordinator-1, opened by planner-1, builder: high\n\nbuild it", item))
		w.rested("builder-1", reminder)
		asks()
		w.rested("builder-1")
		later(14)
		w.atWork = true
		later(2)
		asks()
		later(1)
		w.atWork = false
		w.rested("builder-1", reminder)
		later(13)
		later(1,
			fmt.Sprintf("coordinator-1 hears: The agent on %d stopped again before it was finished. Nobody else has been started.", item),
			fmt.Sprintf("coordinator-1 hears: %d from builder-1, opened by planner-1, builder: high\n\nbuild it", item))
	})
}

// A stage that needs a yes of the person does not stand still unnoticed: the
// manager hears of it, and with his answer it goes on. What he puts to the person
// himself he hears only once it has waited.
func TestTheManagerAnswersForThePerson(t *testing.T) {
	bothWays(t, func(w *world) {
		change := w.change()
		yes := w.order("coordinator-1", "person", "may it?", []number.N{change})
		test := w.order("coordinator-1", "tester", "test", []number.N{yes})
		w.end(change, number.Good, "", fmt.Sprintf("manager-1 hears: %d from coordinator-1 after %d for person\n\nmay it?", yes, change))
		if with := w.item(yes).With; with != "person" {
			t.Errorf("the item is with %s", with)
		}
		w.rested("manager-1")
		w.pass(yes, "manager-1", "done", "yes", nil,
			fmt.Sprintf("tester-1 hears: %d from coordinator-1 after %d\n\ntest", test, yes))

		withPerson := func(item number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				if list := w.tracker.List(a, project); len(list) != 1 || list[0].N != item || list[0].With != "person" {
					t.Errorf("List does not show %d with the person: %+v", item, list)
				}
			})
		}
		w.pass(test, "coordinator-1", "person", "", nil,
			fmt.Sprintf("manager-1 hears: %d from coordinator-1 for person\n\ntest", test),
			fmt.Sprintf("tester-1 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", test))
		withPerson(test)
		w.pass(test, "manager-1", "person", "", nil)
		withPerson(test)
		late := w.change()
		w.pass(test, "manager-1", "person", "", []number.N{late})
		withPerson(test)
		w.end(late, number.Good, "", fmt.Sprintf(
			"manager-1 hears: %d from manager-1 after %d for person, opened by coordinator-1\n\ntest", test, late))
		withPerson(test)
	})
}

// In a pause only the person's word begins a turn. Without this he would get no answer, or
// a test that ends would begin the manager's turn, and nobody would notice.
func TestOnlyWhatThePersonSaysForNowIsHisWord(t *testing.T) {
	bothWays(t, func(w *world) {
		says := func(want, when string) {
			t.Helper()
			if w.by != want {
				t.Errorf("%s: %q says it, not %q", when, w.by, want)
			}
		}
		wish := w.order("person", "manager", "a wish", nil, "manager-1 hears: # from person\n\na wish")
		says("person", "opened for now")
		w.pass(wish, "manager-1", "person", "", nil)
		w.pass(wish, "person", "manager", "", nil, fmt.Sprintf("manager-1 hears: %d from person\n\na wish", wish))
		says("person", "passed on for now")
		w.step(func(a *storage.Act) {
			if err := w.tracker.Change(a, wish, "person", "another"); err != nil {
				t.Error(err)
			}
		}, fmt.Sprintf("manager-1 hears: %d from person\n\nanother", wish))
		says("person", "changed")

		test := w.change()
		later := w.order("person", "manager", "later", []number.N{test})
		w.end(test, number.Good, "", fmt.Sprintf("manager-1 hears: %d from person after %d\n\nlater", later, test))
		says("", "opened for after a test")
		w.order("person", "manager", "now", []number.N{test}, fmt.Sprintf("manager-1 hears: # from person after %d\n\nnow", test))
		says("person", "opened for after a test that is good already")
		w.order("planner-1", "manager", "a question", nil, "manager-1 hears: # from planner-1\n\na question")
		says("planner-1", "opened by an agent")
	})
}

// Every order begins once, when there is a place for it, and no builder is
// started for one that still waits. Another number of places counts at once, and takes
// none away; with 0 none begins, also not one that another waits for.
func TestTheOldestOrderBeginsWhenAPlaceIsFree(t *testing.T) {
	bothWays(t, func(w *world) {
		w.setOrders(2)
		first := w.order("planner-1", "builder", "one", nil, "builder-1 hears: # from planner-1, builder: high\n\none")
		second := w.order("planner-1", "builder", "two", nil, "builder-2 hears: # from planner-1, builder: high\n\ntwo")
		third := w.order("planner-1", "builder", "three", nil)
		fourth := w.order("planner-1", "builder medium", "four", nil)
		fifth := w.order("planner-1", "builder", "five", nil)
		sixth := w.order("planner-1", "builder xhigh", "six", nil)

		w.step(func(a *storage.Act) {
			if err := w.tracker.Change(a, fourth, "planner-1", "builder xhigh"); err != nil {
				t.Error(err)
			}
		})
		w.pass(third, "planner-1", "dropped", "not needed", nil)
		w.pass(fifth, "planner-1", "architect", "", nil,
			fmt.Sprintf("architect-1 hears: %d from planner-1, builder: high\n\nfive", fifth))

		question := w.change()
		w.pass(first, "coordinator-1", "coordinator-1", "", []number.N{question},
			fmt.Sprintf("builder-1 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", first))
		w.end(question, number.Good, "", fmt.Sprintf("coordinator-1 hears: %d from coordinator-1 after %d, opened by planner-1, builder: high\n\none", first, question))
		w.pass(first, "coordinator-1", "builder-1", "", nil,
			fmt.Sprintf("builder-1 hears: %d from coordinator-1, opened by planner-1, builder: high\n\none", first))

		// A run does not give the place back, only a change on main does, also if a review follows.
		test, conflicting, right := w.change(), w.change(), w.change()
		w.pass(first, "builder-1", "architect-1", "", []number.N{test})
		w.end(test, number.Good, "", fmt.Sprintf("architect-1 hears: %d from builder-1 after %d, opened by planner-1, builder: high\n\none", first, test))
		w.pass(first, "architect-1", "builder-1", "", nil,
			fmt.Sprintf("builder-1 hears: %d from architect-1, opened by planner-1, builder: high\n\none", first))
		w.pass(first, "builder-1", "done", "", []number.N{conflicting})
		w.end(conflicting, number.Bad, "conflict in a.go",
			fmt.Sprintf("builder-1 hears: %d from %d, opened by planner-1, builder: high\n\none\n\n%[2]d: conflict in a.go", first, conflicting))
		w.pass(first, "builder-1", "reviewer-9", "", []number.N{right})
		w.isChange = true
		w.end(right, number.Good, "",
			fmt.Sprintf("reviewer-9 hears: %d from builder-1 after %d, opened by planner-1, builder: high\n\none\n\n%d: conflict in a.go", first, right, conflicting),
			fmt.Sprintf("builder-3 hears: %d from planner-1, builder: medium\n\nbuilder xhigh", fourth))

		if w.efforts["builder-3"] != "medium" {
			t.Errorf("after editing the fourth order: %v", w.efforts)
		}
		seventh := w.order("planner-1", "builder", "seven", nil)
		w.pass(second, "builder-2", "builder-2", "", []number.N{seventh},
			fmt.Sprintf("builder-4 hears: %d from planner-1, builder: high\n\nseven", seventh))
		eighth := w.order("planner-1", "builder", "eight", nil)
		ninth := w.order("planner-1", "builder", "nine", []number.N{eighth})
		w.pass(seventh, "builder-4", "builder-4", "", []number.N{ninth},
			fmt.Sprintf("builder-5 hears: %d from planner-1, builder: high\n\neight", eighth))

		// An order begins to wait for its finding by news, not by a pass.
		w.pass(fourth, "builder-3", "reviewer", "", nil,
			fmt.Sprintf("reviewer-1 hears: %d from builder-3, opened by planner-1, builder: medium\n\nbuilder xhigh", fourth))
		finding, run := w.order("reviewer-1", "builder", "a fault", nil), w.change()
		w.pass(fourth, "reviewer-1", "done", "", []number.N{run})
		w.end(run, number.Good, "", fmt.Sprintf("builder-6 hears: %d from reviewer-1, builder: high\n\na fault", finding))

		w.order("planner-1", "builder", "ten", nil)
		w.setOrders(1) // of the five that are under way nobody loses his
		w.step(func(a *storage.Act) {
			for _, n := range []int{-1, 1_000_000} {
				if err := w.tracker.SetOrders(a, project, n); err == nil || w.tracker.Orders(a, project) != 1 {
					t.Errorf("%d orders at once: %v, and it is %d", n, err, w.tracker.Orders(a, project))
				}
			}
		})
		w.setOrders(6, fmt.Sprintf("builder-7 hears: %d from planner-1, builder: xhigh\n\nsix", sixth))

		w.setOrders(0)
		needed := w.order("planner-1", "builder", "eleven", nil)
		w.pass(sixth, "builder-7", "builder-7", "", []number.N{needed})
		w.setOrders(1, fmt.Sprintf("builder-8 hears: %d from planner-1, builder: high\n\neleven", needed))
	})
}

// Main does not stay red without somebody who has to mend it, and he has that once.
func TestTheTestArchitectHasAnItemWhenMainIsRed(t *testing.T) {
	const words = "Main does not pass its check. Nothing is merged until a change makes it pass. The output:"
	bothWays(t, func(w *world) {
		// news tells of a change in the project while main is red, and gives the item
		// that is expected with this text; "": none is.
		news := func(project, output, text string) (item number.N) {
			t.Helper()
			w.news = tracker.Change{Project: project, Main: number.State{Is: number.Bad, Why: output}}
			n := w.change()
			w.step(func(a *storage.Act) {
				w.tracker.Changed(a, n)
				for _, open := range w.tracker.List(a, project) {
					item = open.N
				}
				if text != "" && len(w.told) == 1 {
					w.told[0] = strings.Replace(w.told[0], fmt.Sprint(item), "#", 1)
				}
			}, hears(text)...)
			return item
		}
		news(project, "red: TestX", "")
		w.isChange = true
		first := news(project, "red: TestX", words+"\n\nred: TestX")
		news(project, "red: TestX", "")
		news(elsewhere, "red: TestY", words+"\n\nred: TestY")

		w.pass(first, "test-architect", "builder-7", "", nil,
			fmt.Sprintf("builder-7 hears: %d from test-architect, opened by main is red, builder: high\n\n%s\n\nred: TestX", first, words))
		news(project, "red: TestX", "")
		repair := w.change()
		w.pass(first, "builder-7", "done", "", []number.N{repair})
		news(project, "red: TestX", "")
		w.news.Main = number.State{Is: number.Good}
		w.end(repair, number.Good, "")
		if is := w.item(first).State.Is; is != number.Good {
			t.Errorf("the repair is on main, and the item is %v", is)
		}

		if second := news(project, "", words); second == first {
			t.Error("main is red again, and there is no new item")
		}
		news(project, "", "")
	})
}

// The way to main does not stay closed in silence: the repair of a red main begins
// although every place is taken by an order that waits for main, and whoever hands
// in one that does not mend main has the item again.
func TestARepairOfMainBeginsAndComesBackUntilMainIsGreen(t *testing.T) {
	defer func() { waiting.Now = time.Now }()
	bothWays(t, func(w *world) {
		now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
		waiting.Now = func() time.Time { return now }
		w.setOrders(1)
		order := w.order("planner-1", "builder", "one", nil, "builder-1 hears: # from planner-1, builder: high\n\none")
		stuck, repair, right := w.change(), w.change(), w.change()
		w.pass(order, "builder-1", "done", "", []number.N{stuck})

		w.isChange = true
		w.news = tracker.Change{Project: project, Main: number.State{Is: number.Bad, Why: "red: TestX"}}
		var item number.N
		w.step(func(a *storage.Act) {
			w.tracker.Changed(a, stuck)
			item = w.tracker.List(a, project)[1].N
			w.told = nil // what he hears, the test above shows
		})
		text := w.item(item).Text
		w.pass(item, "test-architect", "builder", "", nil,
			fmt.Sprintf("builder-2 hears: %d from test-architect, opened by main is red, builder: high\n\n%s", item, text))
		w.order("planner-1", "builder", "two", nil)

		// It comes back also from waiting for something else, after half an hour.
		w.pass(item, "builder-2", "reviewer", "", []number.N{w.change()})
		now = now.Add(29 * time.Minute)
		w.end(stuck, number.Open, "")
		now = now.Add(time.Minute)
		w.end(stuck, number.Open, "", fmt.Sprintf(
			"builder-2 hears: %d from %d, opened by main is red, builder: high\n\n%s\n\n%[2]d: red: TestX", item, stuck, text))
		text = w.item(item).Text

		w.pass(item, "builder-2", "reviewer", "", []number.N{repair})
		w.end(stuck, number.Open, "")
		w.news.Main.Why = "red: TestY"
		w.end(repair, number.Open, "", fmt.Sprintf(
			"builder-2 hears: %d from %d, opened by main is red, builder: high\n\n%s\n\n%[2]d: red: TestY", item, repair, text))
		w.end(repair, number.Open, "")

		w.pass(item, "builder-2", "", "", []number.N{right}) // as a hand-in without a name does
		w.news.Main = number.State{Is: number.Good}
		w.end(right, number.Good, "", fmt.Sprintf(
			"reviewer-1 hears: %d from builder-2 after %d, opened by main is red, builder: high\n\n%s\n\n%d: red: TestY", item, right, text, repair))
	})
}

// hears is what test-architect is to hear of an item with this text; "": nothing.
func hears(text string) []string {
	if text == "" {
		return nil
	}
	return []string{"test-architect hears: # from main is red\n\n" + text}
}

// A promise for a time is kept once, not while a number is still open, and also
// when the time passes while the program is closed. The clock itself comes due only
// for the order at the beginning. All other times are an hour or more away: Start
// does the same.
func TestAPromiseForATimeIsKeptOnce(t *testing.T) {
	defer func() { waiting.Now = time.Now }()
	bothWays(t, func(w *world) {
		nine := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
		clock := func(now time.Time, want ...string) {
			t.Helper()
			waiting.Now = func() time.Time { return now }
			w.step(func(a *storage.Act) { w.tracker.Start(a) }, want...)
		}
		open := func(by, text string, at time.Time, numbers ...number.N) (n number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				n, _ = w.tracker.Open(a, project, by, "tester-1", text, tracker.After{Numbers: numbers, Time: at}, "")
			})
			return n
		}
		waits := func(item number.N, at time.Time, numbers ...number.N) {
			t.Helper()
			if after := w.item(item).After; !after.Time.Equal(at) || !slices.Equal(after.Numbers, numbers) {
				t.Errorf("%d waits for %v, not for %v and %v", item, after, numbers, at)
			}
		}

		waiting.Now = time.Now
		var order number.N
		w.step(func(a *storage.Act) {
			order, _ = w.tracker.Open(a, project, "planner-1", "builder", "soon", tracker.After{Time: time.Now().Add(50 * time.Millisecond)}, "xhigh")
		})
		var told []string
		for end := time.Now().Add(10 * time.Second); len(told) == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			w.store.Act(func(a *storage.Act) error { told = w.told; return nil })
		}
		if want := []string{fmt.Sprintf("builder-1 hears: %d from planner-1, builder: xhigh\n\nsoon", order)}; !slices.Equal(told, want) {
			w.Fatalf("the clock told %q, not %q", told, want)
		}

		clock(nine.Add(-12 * time.Hour))
		early, late, bad := w.change(), w.change(), w.change()
		alone, first := open("tester-1", "only the time", nine), open("planner-1", "the number first", nine, early)
		last, back := open("planner-1", "the number last", nine, late), open("planner-1", "a bad number", nine, bad)
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "builder-1", "it is nine", tracker.After{Time: nine})
		})
		w.end(early, number.Good, "")
		w.end(bad, number.Bad, "red",
			fmt.Sprintf("planner-1 hears: %d from %d\n\na bad number\n\n%[2]d: red", back, bad))
		clock(nine.Add(-time.Hour))
		w.rested("tester-1") // has nothing yet
		waits(alone, nine)
		waits(first, nine)
		waits(last, nine, late)

		clock(nine,
			fmt.Sprintf("tester-1 hears: %d from tester-1\n\nonly the time", alone),
			fmt.Sprintf("tester-1 hears: %d from planner-1 after %d\n\nthe number first", first, early),
			"builder-1 hears: it is nine")
		clock(nine.Add(time.Hour))
		waits(alone, time.Time{})
		waits(last, time.Time{}, late)
		w.end(late, number.Good, "", fmt.Sprintf("tester-1 hears: %d from planner-1 after %d\n\nthe number last", last, late))
		w.step(func(a *storage.Act) {
			w.tracker.Wake(a, "builder-1", "it was nine", tracker.After{Time: nine})
		}, "builder-1 hears: it was nine")
		clock(nine.Add(2 * time.Hour))
	})
}

// A look at a part comes due by itself: after so many changes, or a while after the
// first one, and never a second time while somebody still has the last one.
func TestALookComesAfterChanges(t *testing.T) {
	defer func() { waiting.Now = time.Now }()
	bothWays(t, func(w *world) {
		nine := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
		waiting.Now = func() time.Time { return nine }
		w.isChange = true
		// lands gives a change of these files that is on main. In what is to be heard, # is its number.
		lands := func(files string, want ...string) (n number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				n = a.Number()
				w.news = tracker.Change{Project: project, OnMain: true, Files: append(strings.Fields(files), "core/main.go", "docs/x.md")}
				w.tracker.Changed(a, n)
				for i := range want {
					want[i] = strings.ReplaceAll(want[i], "#", fmt.Sprint(n))
				}
			}, want...)
			return n
		}
		open := func() (item number.N) {
			t.Helper()
			w.step(func(a *storage.Act) {
				for _, i := range w.tracker.List(a, project) {
					item = i.N
				}
			})
			return item
		}
		clock := func(now time.Time, want ...string) {
			t.Helper()
			waiting.Now = func() time.Time { return now }
			w.step(func(a *storage.Act) { w.tracker.Start(a) }, want...)
		}

		w.step(func(a *storage.Act) {
			w.tracker.Whenever(a, tracker.Automation{Project: project, Name: "look", To: "architect-1", Text: "Look at it.",
				When: tracker.When{Changes: 3, In: "core/*", Latest: 24 * time.Hour}})
		})
		heard := func(item number.N, changes string) string {
			return fmt.Sprintf("architect-1 hears: %d from look\n\nLook at it.\n\n%s", item, changes)
		}
		one, two := lands("core/tracker/a.go"), lands("core/tracker/internal/b.go core/tracker/a.go")
		agents := lands("core/agents/a.go")
		// The item gets the number after that of the change.
		three := agents + 2 // agents+1 is the count of core/agents
		lands("core/tracker/c.go", heard(three+1, fmt.Sprintf("core/tracker: %d, %d, #", one, two)))

		first := open()
		four, five, six := lands("core/tracker/a.go"), lands("core/tracker/a.go"), lands("core/tracker/a.go")
		seven := lands("core/tracker/a.go")
		w.pass(first, "architect-1", "done", "", nil,
			heard(seven+1, fmt.Sprintf("core/tracker: %d, %d, %d, %d", four, five, six, seven)))

		clock(nine.Add(23 * time.Hour))
		clock(nine.Add(24*time.Hour), heard(seven+2, fmt.Sprintf("core/agents: %d", agents)))
		clock(nine.Add(72 * time.Hour))

		w.step(func(a *storage.Act) {
			for _, set := range []tracker.Automation{
				{Project: project, Name: "gone", To: "tester", When: tracker.When{Changes: 2}},
				{Project: project, Name: "look", To: "reviewer", When: tracker.When{Changes: 5}},
				{Project: project, Name: "gone"},
				{Project: elsewhere, Name: "elsewhere", To: "tester", When: tracker.When{Changes: 2}},
			} {
				w.tracker.Whenever(a, set)
			}
			got := ""
			for _, w := range w.tracker.Automations(a, project) {
				got += fmt.Sprintf("%s, %d changes, red %t, to %s\n", w.Name, w.When.Changes, w.When.Red, w.To)
			}
			if want := "main is red, 0 changes, red true, to test-architect\nlook, 5 changes, red false, to reviewer\n"; got != want {
				t.Errorf("the automations are %q, not %q", got, want)
			}
		})
	})
}

// A stage is not accepted while a finding of its review is open, also one that the
// reviewer opened only when he looked at the correction of another. What he opened
// to follow his review does not hold it up, nor what he finds in another one meanwhile.
func TestAReviewEndsWithItsFindings(t *testing.T) {
	bothWays(t, func(w *world) {
		review := w.order("coordinator-1", "reviewer", "review", nil, "reviewer-1 hears: # from coordinator-1\n\nreview")
		acceptance := w.order("coordinator-1", "coordinator", "accept", []number.N{review})
		finding := w.order("reviewer-1", "builder", "a fault", nil, "builder-1 hears: # from reviewer-1, builder: high\n\na fault")
		later := w.order("reviewer-1", "tester", "test it", []number.N{review})
		w.pass(review, "reviewer-1", "done", "", nil)
		w.order("coordinator-1", "reviewer-1", "another review", nil, "reviewer-1 hears: # from coordinator-1\n\nanother review")
		w.order("reviewer-1", "builder-9", "elsewhere", nil, "builder-9 hears: # from reviewer-1, builder: high\n\nelsewhere")

		w.pass(finding, "builder-1", "done", "", nil,
			fmt.Sprintf("reviewer-1 hears: %d from builder-1, opened by reviewer-1, builder: high\n\na fault", finding))
		second := w.order("reviewer-1", "builder", "another", nil, "builder-2 hears: # from reviewer-1, builder: high\n\nanother")
		w.pass(finding, "reviewer-1", "done", "", nil)
		if now := w.item(review); now.State.Is != number.Open || !slices.Equal(now.After.Numbers, []number.N{second}) {
			t.Errorf("the review does not wait for its second finding: %+v", now)
		}
		w.pass(second, "reviewer-1", "done", "", nil,
			fmt.Sprintf("coordinator-1 hears: %d from coordinator-1 after %d\n\naccept", acceptance, review),
			fmt.Sprintf("tester-1 hears: %d from reviewer-1 after %d\n\ntest it", later, review),
			fmt.Sprintf("builder-2 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", second))

		passed := w.order("coordinator-1", "reviewer", "review", nil, "reviewer-2 hears: # from coordinator-1\n\nreview")
		third := w.order("reviewer-2", "builder", "a third", nil, "builder-3 hears: # from reviewer-2, builder: high\n\na third")
		w.pass(passed, "reviewer-2", "coordinator", "", nil,
			fmt.Sprintf("coordinator-1 hears: %d from reviewer-2, opened by coordinator-1\n\nreview", passed))
		w.pass(passed, "coordinator-1", "done", "", nil)
		w.pass(third, "builder-3", "done", "", nil,
			fmt.Sprintf("reviewer-2 hears: %d from builder-3, opened by reviewer-2, builder: high\n\na third", third))
		fourth := w.order("reviewer-2", "builder", "a fourth", nil, "builder-4 hears: # from reviewer-2, builder: high\n\na fourth")
		w.pass(third, "coordinator-1", "dropped", "no fault", nil,
			fmt.Sprintf("coordinator-1 hears: %d from %d\n\nreview\n\n%[2]d: no fault", passed, third),
			fmt.Sprintf("reviewer-2 hears: Ticket %d, which you opened, was dropped by coordinator-1: “no fault”.", third))

		stands := func(when string, want number.N) {
			t.Helper()
			if now := w.item(passed); now.State.Is != number.Open || !slices.Equal(now.After.Numbers, []number.N{want}) {
				t.Errorf("%s, the review does not wait for %d: %+v", when, want, now)
			}
		}
		w.pass(passed, "coordinator-1", "reviewer", "", nil, fmt.Sprintf(
			"reviewer-3 hears: %d from coordinator-1\n\nreview\n\n%d: no fault", passed, third))
		w.pass(passed, "reviewer-3", "done", "", nil)
		stands("ended by its second reviewer", fourth)
		w.pass(passed, "coordinator-1", "done", "", nil)
		stands("ended again by the coordinator", fourth)
		w.pass(fourth, "qa-lead-1", "done", "", nil,
			fmt.Sprintf("builder-4 hears: Ticket %d was taken from you: “”. Nothing more is needed on it.", fourth))
		if is := w.item(passed).State.Is; is != number.Good {
			t.Errorf("the QA lead has ended the last finding, and the review is %v", is)
		}

		// A role that the project has written checks too if its last word says so.
		for by, checks := range map[string]bool{"security-reviewer-1": true, "test-architect-1": false, "reviewer-of-texts-1": false} {
			look := w.order("coordinator-1", by, "look", nil, by+" hears: # from coordinator-1\n\nlook")
			fault := w.order(by, "builder-9", "a fault", nil, fmt.Sprintf("builder-9 hears: # from %s, builder: high\n\na fault", by))
			w.pass(look, by, "done", "", nil)
			if waits := w.item(look).State.Is == number.Open; waits != checks {
				t.Errorf("the look of %s waits for its finding: %t", by, waits)
			}
			var back []string
			if checks {
				back = []string{fmt.Sprintf("%s hears: %d from builder-9, opened by %[1]s, builder: high\n\na fault", by, fault)}
			}
			w.pass(fault, "builder-9", "done", "", nil, back...)
		}
	})
}

// A correction does not count as settled before the reviewer who asked for it has
// seen it, also if the builder names nobody and his first commit comes back.
func TestACorrectionGoesToWhoAskedForIt(t *testing.T) {
	bothWays(t, func(w *world) {
		order := w.order("planner-1", "builder", "build it", nil, "builder-1 hears: # from planner-1, builder: high\n\nbuild it")
		w.pass(order, "builder-1", "reviewer", "", nil,
			fmt.Sprintf("reviewer-1 hears: %d from builder-1, opened by planner-1, builder: high\n\nbuild it", order))
		w.pass(order, "reviewer-1", "builder-1", "a fault", nil,
			fmt.Sprintf("builder-1 hears: %d from reviewer-1, opened by planner-1, builder: high\n\nbuild it\n\nreviewer-1:\na fault", order))
		red, right := w.change(), w.change()
		w.pass(order, "builder-1", "", "", []number.N{red})
		text := fmt.Sprintf("build it\n\nreviewer-1:\na fault\n\n%d: red: TestX", red)
		w.end(red, number.Bad, "red: TestX", fmt.Sprintf("builder-1 hears: %d from %d, opened by planner-1, builder: high\n\n%s", order, red, text))
		w.pass(order, "builder-1", "", "", []number.N{right})
		w.end(right, number.Good, "",
			fmt.Sprintf("reviewer-1 hears: %d from builder-1 after %d, opened by planner-1, builder: high\n\n%s", order, right, text))
		w.pass(order, "reviewer-1", "done", "", nil)
		if is := w.item(order).State.Is; is != number.Good {
			t.Errorf("the reviewer has ended it, and it is %v", is)
		}
	})
}
