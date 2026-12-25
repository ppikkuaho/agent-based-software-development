// Package tracker knows what is open and who is next. An item is with exactly
// one: an agent, the person, or what it waits for. Only whoever gets it hears of
// it.
package tracker

import (
	"time"

	"core/agents"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker/internal/reminders"
	"core/tracker/internal/waiting"
)

// After is what something waits for: numbers that all have to be good, or a time.
type After struct {
	Numbers []number.N
	Time    time.Time
}

// Item is something that somebody owes: who has it, from whom, since when, and
// what it waits for.
type Item struct {
	N                         number.N
	Project, From, With, Text string
	After                     After
	State                     number.State
	Since                     time.Time

	// Wake is what the agent that has the item waits to be woken for. Only List
	// fills it in; in Look it is empty.
	Wake []number.N
}

// Door is all that the other parts know of the Tracker. by is who calls.
type Door interface {
	// Open makes an item: to owes this now, or once after is good. to is an agent,
	// a role or the person. If a number in after is bad, also if it already was,
	// the item goes to by, who opened it, with the reason.
	Open(a *storage.Act, project, by, to, text string, after After) number.N

	// Pass hands an item on, or ends it: done or dropped. If a number in after
	// is bad, also if it already was, the item goes to by, who passed it, with the
	// reason. It returns an error if there is no such item, if it has ended, or if
	// by neither has it nor opened it and is neither coordinator nor manager. That
	// the item is already handed in is no error.
	Pass(a *storage.Act, item number.N, by, to, text string, after After) error

	// Change gives an item a new text, also after the start. Whoever has it is
	// told. It returns an error in the same cases as Pass.
	Change(a *storage.Act, item number.N, by, text string) error

	// Wake brings the agent who one message, when all in after are good or one is
	// bad, also if that is so already: text, and below it the bad number with its
	// reason. A number that does not exist is bad. Nothing is owed.
	Wake(a *storage.Act, who, text string, after After)

	// Look gives one item. False: item is no item.
	Look(a *storage.Act, item number.N) (Item, bool)

	// List gives what is open in the project.
	List(a *storage.Act, project string) []Item

	// Changed is called by main.go when something that has a number has news. A
	// number that nothing waits for is ignored.
	Changed(a *storage.Act, n number.N)

	// Rested is called by main.go when an agent's turn has ended. If an item is
	// still with the agent, it is reminded once; then the coordinator has the item.
	Rested(a *storage.Act, agent string)

	// Start does nothing. News and what follows from it are recorded in one act,
	// so nothing can be missed while the program is away. What ended meanwhile is
	// found by the other parts, and their news comes through Changed and Rested.
	Start(a *storage.Act)
}

type door struct {
	waiting   waiting.Waiting
	reminders reminders.Reminders
}

// New makes the part. look gives the state of anything that has a number: an
// item, a run or a change. False: nothing has that number.
func New(s *storage.Store, x agents.Door, d documents.Door,
	look func(a *storage.Act, n number.N) (number.State, bool)) Door {
	r := reminders.Reminders{Agents: x}
	return door{waiting: waiting.New(look, r.Met), reminders: r}
}

func (door) Open(a *storage.Act, project, by, to, text string, after After) number.N {
	panic("not built yet: tracker.Open")
}

func (door) Pass(a *storage.Act, item number.N, by, to, text string, after After) error {
	panic("not built yet: tracker.Pass")
}

func (door) Change(a *storage.Act, item number.N, by, text string) error {
	panic("not built yet: tracker.Change")
}

func (d door) Wake(a *storage.Act, who, text string, after After) {
	if !after.Time.IsZero() {
		panic("not built yet: waiting for a time")
	}
	d.waiting.Until(a, d.reminders.Wake(a, who, text), after.Numbers)
}

func (door) Look(a *storage.Act, item number.N) (Item, bool) { panic("not built yet: tracker.Look") }

func (door) List(a *storage.Act, project string) []Item { panic("not built yet: tracker.List") }

func (d door) Changed(a *storage.Act, n number.N) { d.waiting.Changed(a, n) }

func (door) Rested(a *storage.Act, agent string) { panic("not built yet: tracker.Rested") }

func (door) Start(a *storage.Act) {}
