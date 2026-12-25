// Package items knows who has an item, who may move it, where its text lies, and
// who is told what.
package items

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"core/agents"
	"core/documents"
	"core/number"
	"core/storage"
)

// After is what something waits for: numbers that all have to be good, and
// a Time that has to have come. Zero: no time.
type After struct {
	Numbers []number.N
	Time    time.Time
}

// Item is something that somebody owes: who has it, from whom, since when, and
// what it waits for. While it waits, With is whoever gets it then, or done or
// dropped if it ends then.
type Item struct {
	N                         number.N
	Project, From, With, Text string
	After                     After
	State                     number.State
	Since                     time.Time

	// Wake is what the agent that has the item waits to be woken for. Only List
	// of the door fills it in; here it is always empty.
	Wake []number.N

	// WakeAt is the earliest time at which that agent waits to be woken, zero if
	// there is none. Only List of the door fills it in too.
	WakeAt time.Time
}

// In place of somebody who gets the item, these end it.
const (
	done    = "done"
	dropped = "dropped"
)

const coordinator = "coordinator"

// Waiting is what this part needs of internal/waiting. Until and Changed may call
// Met before they return, and ask for the state of any item.
type Waiting interface {
	// Until: from now on id waits for these numbers and this time, and for nothing
	// else.
	Until(a *storage.Act, id number.N, numbers []number.N, at time.Time)

	// Left gives the numbers and the time that id still waits for; neither: it
	// does not wait.
	Left(a *storage.Act, id number.N) ([]number.N, time.Time)

	// Changed says that n has news.
	Changed(a *storage.Act, n number.N)
}

// Items does what the door of the Tracker says of items.
type Items struct {
	agents    agents.Door
	documents documents.Door
	waiting   Waiting
	look      func(a *storage.Act, n number.N) (number.State, bool)
}

// New makes the part. look gives the state of anything that has a number.
func New(x agents.Door, d documents.Door, w Waiting,
	look func(a *storage.Act, n number.N) (number.State, bool)) Items {
	return Items{x, d, w, look}
}

// record is what is kept of an item. Its text lies in Documents, and what it
// waits for in internal/waiting.
type record struct {
	N                           number.N
	Project, Opener, From, With string
	Reason                      string // the text of the last pass
	State                       number.State
	Since                       time.Time
}

var records = storage.Of[record]("tracker", "item")

func (t Items) Open(a *storage.Act, project, by, to, text string, after After) number.N {
	r := record{N: a.Number(), Project: project, Opener: by}
	t.write(a, r, by, text)
	t.move(a, r, by, to, text, after)
	return r.N
}

func (t Items) Pass(a *storage.Act, item number.N, by, to, text string, after After) error {
	r, err := t.movable(a, item, by)
	if err != nil {
		return err
	}
	had, waited := r.With, t.waits(a, item)
	if text != "" {
		t.write(a, r, by, added(t.text(a, r), by, text))
	}
	t.move(a, r, by, to, text, after)

	// Only now is it certain who has the item: to may be a role, and after may be
	// good or bad already.
	r, _ = records.Get(a, item)
	if !waited && had != by && (r.With != had || t.waits(a, item)) {
		t.agents.Tell(a, r.Project, had, taken(item, text))
	}
	return nil
}

func (t Items) Change(a *storage.Act, item number.N, by, text string) error {
	r, err := t.movable(a, item, by)
	if err != nil {
		return err
	}
	t.write(a, r, by, text)
	if r.With != by && !t.waits(a, item) {
		t.agents.Tell(a, r.Project, r.With, message(item, by, text, ""))
	}
	return nil
}

// Look gives one item. False: item is no item.
func (t Items) Look(a *storage.Act, item number.N) (Item, bool) {
	r, ok := records.Get(a, item)
	if !ok {
		return Item{}, false
	}
	return t.item(a, r), true
}

// List gives what is open in the project. State.Why of an item that waits says
// what is known of the numbers it waits for.
func (t Items) List(a *storage.Act, project string) []Item {
	var list []Item
	for _, r := range records.All(a) {
		if r.State.Is != number.Open || r.Project != project {
			continue
		}
		i := t.item(a, r)
		var whys []string
		for _, n := range i.After.Numbers {
			if state, _ := t.look(a, n); state.Why != "" {
				whys = append(whys, about(n, state.Why))
			}
		}
		i.State.Why = strings.Join(whys, "\n")
		list = append(list, i)
	}
	return list
}

// Held gives the open items that the agent has. One that waits is with nobody.
func (t Items) Held(a *storage.Act, agent string) []Item {
	var held []Item
	for _, r := range records.All(a) {
		if r.State.Is == number.Open && r.With == agent && !t.waits(a, r.N) {
			held = append(held, t.item(a, r))
		}
	}
	return held
}

// Met is called when the item id waits for nothing any more: all is good if bad is
// empty, otherwise bad is the reason, and the item goes back to whoever passed it
// on. False: id is no item.
func (t Items) Met(a *storage.Act, id number.N, bad string) bool {
	r, ok := records.Get(a, id)
	if !ok {
		return false
	}
	if bad != "" {
		r.With = r.From
	}
	r.Since = time.Now()
	switch r.With {
	case done:
		r.State = number.State{Is: number.Good}
	case dropped:
		r.State = number.State{Is: number.Bad, Why: r.Reason}
	default:
		if agent := t.agents.Tell(a, r.Project, r.With, message(id, r.From, t.text(a, r), bad)); agent != "" {
			r.With = agent
		}
	}
	records.Put(a, id, r)
	if r.State.Is != number.Open {
		t.waiting.Changed(a, id)
	}
	return true
}

// move records who gets the item, and from whom. Met does the rest, maybe before
// Until returns, so nobody may record the r of before after this.
func (t Items) move(a *storage.Act, r record, by, to, reason string, after After) {
	r.From, r.With, r.Reason, r.Since = by, to, reason, time.Now()
	records.Put(a, r.N, r)
	t.waiting.Until(a, r.N, after.Numbers, after.Time)
}

// movable gives the item if by may pass or change it. The error says how the item
// stands. While it waits, whoever passed it on counts as having it, because it
// would come back to him.
func (t Items) movable(a *storage.Act, item number.N, by string) (record, error) {
	r, ok := records.Get(a, item)
	if !ok {
		return r, fmt.Errorf("%d:", item)
	}
	switch r.State.Is {
	case number.Good:
		return r, errors.New(about(item, done))
	case number.Bad:
		return r, errors.New(about(item, dropped+": "+r.State.Why))
	}
	has := r.With
	if t.waits(a, item) {
		has = r.From
	}
	if by == has || by == r.Opener {
		return r, nil
	}
	if agent, ok := t.agents.Look(a, by); ok && agent.Role == coordinator {
		return r, nil
	}
	return r, errors.New(about(item, has))
}

func (t Items) waits(a *storage.Act, item number.N) bool {
	numbers, at := t.waiting.Left(a, item)
	return len(numbers) > 0 || !at.IsZero()
}

func (t Items) item(a *storage.Act, r record) Item {
	numbers, at := t.waiting.Left(a, r.N)
	return Item{N: r.N, Project: r.Project, From: r.From, With: r.With, Text: t.text(a, r),
		After: After{numbers, at}, State: r.State, Since: r.Since}
}

func (t Items) text(a *storage.Act, r record) string {
	now, _ := t.documents.Read(a, r.Project, document(r.N), 0)
	return now.Text
}

func (t Items) write(a *storage.Act, r record, by, text string) {
	now, _ := t.documents.Read(a, r.Project, document(r.N), 0)
	if _, err := t.documents.Write(a, r.Project, document(r.N), text, by, now.Version); err != nil {
		panic(fmt.Sprintf("tracker: write the text of %d: %v", r.N, err)) // read in the same act
	}
}

func document(n number.N) string { return fmt.Sprintf("item %d", n) }
