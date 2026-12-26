package items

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
)

const project = "/projects/a.git"

// world stands in for Agents and for internal/waiting, and for all that has a
// number and is no item.
type world struct {
	agents.Door
	items  Items
	told   []string
	states map[number.N]number.State
	left   map[number.N][]number.N
}

func (w *world) Tell(_ *storage.Act, _, _, who, text string) string {
	if who == "person" {
		return ""
	}
	if who == "builder" || who == "coordinator" {
		who += "-1"
	}
	w.told = append(w.told, who+" hears: "+text)
	return who
}

func (w *world) Look(_ *storage.Act, agent string) (agents.Report, bool) {
	hyphen := strings.LastIndex(agent, "-") // a role can have one too
	if hyphen < 0 {
		return agents.Report{}, false
	}
	x := agents.Report{Project: project, Role: agent[:hyphen]}
	if agent[hyphen:] == "-elsewhere" {
		x.Project = "/projects/b.git"
	}
	return x, true
}

func (w *world) state(a *storage.Act, n number.N) (number.State, bool) {
	if item, ok := w.items.Look(a, n); ok {
		return item.State, true
	}
	state, ok := w.states[n]
	return state, ok
}

func (w *world) Left(_ *storage.Act, id number.N) ([]number.N, time.Time) {
	return w.left[id], time.Time{}
}

func (w *world) Until(a *storage.Act, id number.N, numbers []number.N, _ time.Time) {
	delete(w.left, id)
	var left []number.N
	for _, n := range numbers {
		state, ok := w.state(a, n)
		if !ok || state.Is == number.Bad {
			w.items.Met(a, id, fmt.Sprintf("%d: %s", n, state.Why))
			return
		}
		if state.Is == number.Open {
			left = append(left, n)
		}
	}
	if len(left) == 0 {
		w.items.Met(a, id, "")
		return
	}
	w.left[id] = left
}

func (w *world) Changed(a *storage.Act, n number.N) {
	for id, left := range w.left {
		if slices.Contains(left, n) {
			w.Until(a, id, left, time.Time{})
		}
	}
}

func (w *world) end(a *storage.Act, n number.N, is number.Is, why string) {
	w.states[n] = number.State{Is: is, Why: why}
	w.Changed(a, n)
}

func inAct(t *testing.T, do func(a *storage.Act, w *world)) {
	t.Helper()
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := &world{states: map[number.N]number.State{}, left: map[number.N][]number.N{}}
	w.items = New(w, documents.New(s, nil), w, w.state, func(string) int { return 8 })
	s.Act(func(a *storage.Act) error { do(a, w); return nil })
}

// An order that was taken back does not get to main, and none is lost to a slip in
// another project: only those who may move an item can, and a refusal changes nothing.
func TestOnlyWhoMayMovesAnItem(t *testing.T) {
	inAct(t, func(a *storage.Act, w *world) {
		refused := func(item number.N, by, want string) {
			t.Helper()
			before, _ := w.items.Look(a, item)
			told := len(w.told)
			for what, err := range map[string]error{
				"Pass":   w.items.Pass(a, item, by, Done, "report", After{}),
				"Change": w.items.Change(a, item, by, "other"),
			} {
				if err == nil || err.Error() != want {
					t.Errorf("%s of %d by %s gave %v, not %q", what, item, by, err, want)
				}
			}
			if after, _ := w.items.Look(a, item); !reflect.DeepEqual(before, after) || len(w.told) != told {
				t.Errorf("a refusal to %s changed %+v to %+v and told %q", by, before, after, w.told[told:])
			}
		}
		pass := func(item number.N, by, to, text string, after ...number.N) {
			t.Helper()
			if err := w.items.Pass(a, item, by, to, text, After{Numbers: after}); err != nil {
				t.Errorf("Pass of %d by %s: %v", item, by, err)
			}
		}

		gone := w.items.Open(a, project, "planner-1", "builder", "order", After{}, false)
		pass(gone, "planner-1", Dropped, "not needed")
		refused(gone, "builder-1", fmt.Sprintf("%d is dropped: not needed", gone))
		refused(gone, "planner-1", fmt.Sprintf("%d is dropped: not needed", gone))
		refused(99, "planner-1", "There is no item 99.")

		item := w.items.Open(a, project, "planner-1", "builder", "order", After{}, false)
		pass(item, "coordinator-1", "builder-2", "go on")
		refused(item, "builder-1", fmt.Sprintf("%d is with builder-2", item))
		refused(item, "manager", fmt.Sprintf("%d is with builder-2", item))
		for _, role := range []string{Coordinator, Manager, QALead} {
			refused(item, role+"-elsewhere", fmt.Sprintf("%d is with builder-2, in the project %s", item, project))
		}
		pass(item, Person, "builder-elsewhere", "by the person")
		pass(item, "builder-elsewhere", "builder-2", "back") // whoever has it, wherever he belongs

		first, second := a.Number(), a.Number()
		w.end(a, first, number.Open, "")
		w.end(a, second, number.Open, "")
		pass(item, "builder-2", "reviewer-1", "", first)
		refused(item, "reviewer-1", fmt.Sprintf("%d is with builder-2", item)) // gets it only then
		pass(item, "builder-2", Done, "", second)
		w.end(a, first, number.Bad, "conflict")
		if now, _ := w.items.Look(a, item); now.State.Is != number.Open || !slices.Equal(now.After.Numbers, []number.N{second}) {
			t.Errorf("passed on again, the item does not wait only for %d: %+v", second, now)
		}
		w.end(a, second, number.Good, "")
		refused(item, "builder-2", fmt.Sprintf("%d is done", item))
	})
}
