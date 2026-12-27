// Package tracker knows what is open and who is next. An item is with exactly
// one: an agent, the person, or what it waits for. Whoever gets it
// hears of it, and whoever opened it if somebody else drops it.
package tracker

import (
	"core/agents"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker/internal/automations"
	"core/tracker/internal/items"
	"core/tracker/internal/reminders"
	"core/tracker/internal/waiting"
)

// After is what something waits for.
type After = items.After

// Item is something that somebody owes.
type Item = items.Item

// Done and Dropped end an item in place of somebody who gets it. Person is the person.
const Done, Dropped, Person = items.Done, items.Dropped, items.Person

// Nobody is the error for a name that is no agent and no role of the project. It says so
// in full, and that nothing was done.
type Nobody = items.Nobody

// Automation opens an item by itself, each time its When is met.
type Automation = automations.Automation

// When is what an automation looks out for: main is red, or so many changes.
type When = automations.When

// MainIsRed is the name of the automation that comes with the program, the only one
// that is to have When.Red.
const MainIsRed = automations.MainIsRed

// Change is what the Tracker has to know of a change in the merge queue.
type Change = automations.Change

// Door is all that the other parts know of the Tracker. by is who calls.
// Open and Pass take effort only for a new builder. A named builder brings
// its own. Look and List give the last such choice in Item.Effort.
type Door interface {
	// Open makes an item: to owes this now, or once after is good. to is an agent,
	// a role or the person. If a number in after turns bad, the item goes to by, who
	// opened it, with the reason. It returns an error if one is bad already or does
	// not exist, and Nobody if to is none of these; the caller then takes the act back.
	Open(a *storage.Act, project, by, to, text string, after After, effort agents.Effort) (number.N, error)

	// Pass hands an item on, or ends it: done or dropped. An empty to means on to
	// whom the item was going, otherwise done; never back to by, and never dropped.
	// If a number in after turns bad, the item goes to by, who passed it, with the
	// reason. Whoever has the item may pass it, whoever opened it, the coordinator,
	// the manager and the QA lead of its project, the person in every project, and
	// while it waits whoever passed it on; whoever gets it later may not yet. An item for the person stays with the person, and the
	// manager is told. Whoever hands an item to himself, or as the manager to the
	// person, is told only if it has waited. Once it is
	// done, what waited for it goes on; if it is dropped, that comes back with the reason.
	// A reviewer or tester is every agent whose role has that as its last word, such as
	// security-reviewer.
	// An item that a reviewer or tester opened or gave back ends only with him, whoever
	// opened it, the person, or the coordinator, the manager or the QA lead of its project:
	// if anybody else ends it, it goes on to him.
	// Whoever ends an item with done, it first waits for what reviewers and testers opened
	// while they had it, or had something found in it, and is still open, but for what
	// waits for it. One who opened the item himself does not count.
	// Once an item is dropped, whoever opened it is told by whom and why, unless he
	// did it himself; for the person the manager is told, unless he did it.
	// It returns Nobody if the project of the item has no such to, and an error if by is nobody of these, if there is no such item, if it
	// has ended, for a number in after as Open does, or if one of them waits for the
	// item itself, also through others. That the item is already
	// handed in is no error: the new after takes the place of the old one.
	Pass(a *storage.Act, item number.N, by, to, text string, after After, effort agents.Effort) error

	// Change gives an item a new text, also after the start. Whoever has it is
	// told. It returns an error if by may not pass the item, or if there is none or
	// it has ended.
	Change(a *storage.Act, item number.N, by, text string) error

	// Wake brings the agent who one message, when all in after is met, also if it is
	// already, or a number turns bad: text, and below it the bad number with its reason.
	// Nothing is owed, and nobody is left alone for it. It returns an error for a number
	// as Open does. Of two that are met by the same news, the one asked for first comes
	// first.
	Wake(a *storage.Act, who, text string, after After) error

	// Wait is a Wake for an agent that can do nothing until n has ended: until then it is
	// also left alone, and after the message, if it is at rest with no turn about to
	// begin, looked at as by Rested. Repeating the same Wait for who, text and n
	// while it is open does nothing.
	Wait(a *storage.Act, who, text string, n number.N) error

	// Asked says that who has written to somebody. An agent is then left alone for 15
	// minutes, in which the answer can be there, and after that looked at in the same way.
	// If it asks again meanwhile, that does not make them longer: at their end it is
	// reminded and keeps its items, and is left alone anew until the newest are over.
	// For anybody else it does nothing.
	Asked(a *storage.Act, who string)

	// Whenever sets up an automation, in place of the one that has the same name
	// in the project. Without To, that one is gone. While its last item is open,
	// it opens no other; for changes that holds in each folder alone, and they go on
	// being counted. It returns Nobody as Open does.
	Whenever(a *storage.Act, w Automation) error

	// Automations gives every automation that is set up in the project, as it now
	// stands, and "main is red", which comes with the program, but none that is gone.
	Automations(a *storage.Act, project string) []Automation

	// Look gives one item. False: item is no item.
	Look(a *storage.Act, item number.N) (Item, bool)

	// List gives what is open in the project. For an item that waits, State.Why
	// has what is known of the numbers it waits for, or how many places are taken.
	// For one that an agent has, Wake and WakeAt have what the agent waits to be
	// woken for by Wake or Wait.
	List(a *storage.Act, project string) []Item

	// Orders says how many orders may be under way at once in the project, 8 if nobody
	// has said.
	Orders(a *storage.Act, project string) int

	// SetOrders changes that number, which counts at once: if it is higher, the next
	// orders begin, and if it is lower, no order that is under way loses its place. With 0
	// none begins, also not the repair of main. It returns an error if n is below 0 or
	// absurdly large.
	SetOrders(a *storage.Act, project string, n int) error

	// Changed is called by main.go when something that has a number has news. A
	// number that nothing waits for is ignored. If it is a change and main is red,
	// test-architect gets an item with main's output, unless the last one is still
	// open. That one goes back to whoever passed it on, with the output, if it waits
	// for n or has waited for half an hour. It needs no place, but with 0 it waits
	// too. Nobody has to set that up. A change that is on main counts for the
	// automations when its news comes.
	Changed(a *storage.Act, n number.N)

	// Rested is called by main.go when an agent's turn has ended. If an item is
	// still with the agent, it is reminded once; then the coordinator has the item.
	// During a Wait, or the time after Asked, the agent is left alone, as they say. The
	// coordinator is reminded once too, then the manager has it. He is reminded once
	// and keeps the item. Nobody is reminded of what the person has.
	Rested(a *storage.Act, agent string)

	// Start answers whatever waited for a time that came while the program was
	// away, and sets the clock for the others. News and what follows from it are
	// recorded in one act, so nothing else can be missed. What ended meanwhile is
	// found by the other parts, and their news comes through Changed and Rested.
	Start(a *storage.Act)
}

// door has the operations. Each one that may queue an order or free a place ends
// with Fill, before its caller asks who has the item.
type door struct {
	waiting     waiting.Waiting
	items       items.Items
	reminders   reminders.Reminders
	automations automations.Automations
}

// New makes the part. look gives the state of anything that has a number: an
// item, a run or a change. False: nothing has that number.
// change gives a change, false if n is none.
func New(s *storage.Store, x agents.Door, d documents.Door,
	look func(a *storage.Act, n number.N) (number.State, bool),
	change func(a *storage.Act, n number.N) (Change, bool)) Door {
	t := &door{}
	t.waiting = waiting.New(s, look, t.met, t.Start)
	t.items = items.New(x, d, t.waiting, look, func(a *storage.Act, n number.N) bool { _, ok := change(a, n); return ok })
	t.reminders = reminders.Reminders{Agents: x, Items: t.items, Waiting: t.waiting}
	t.automations = automations.Automations{Items: t.items, Waiting: t.waiting, Change: change}
	return t
}

// met brings the answer of waiting to whatever has the number id: an item, a count
// of changes or a wake.
func (t *door) met(a *storage.Act, id number.N, bad string) {
	if !t.items.Met(a, id, bad) && !t.automations.Met(a, id) {
		t.reminders.Met(a, id, bad)
	}
}

func (t *door) Open(a *storage.Act, project, by, to, text string, after After, effort agents.Effort) (number.N, error) {
	if err := t.items.Known(a, project, to); err != nil {
		return 0, err
	}
	if err := t.waiting.Refuse(a, after.Numbers); err != nil {
		return 0, err
	}
	n := t.items.Open(a, project, by, to, text, after, effort)
	t.items.Fill(a)
	return n, nil
}

func (t *door) Pass(a *storage.Act, item number.N, by, to, text string, after After, effort agents.Effort) error {
	if err := t.waiting.Refuse(a, after.Numbers); err != nil {
		return err
	}
	if err := t.items.Pass(a, item, by, to, text, after, effort); err != nil {
		return err
	}
	t.items.Fill(a)
	return nil
}

func (t *door) Change(a *storage.Act, item number.N, by, text string) error {
	return t.items.Change(a, item, by, text)
}

// Without a text, which only Wait and Asked leave out, who is just left alone until then.
func (t *door) Wake(a *storage.Act, who, text string, after After) error {
	if err := t.waiting.Refuse(a, after.Numbers); err != nil {
		return err
	}
	t.waiting.Until(a, t.reminders.Wake(a, who, text, after.Time), after.Numbers, after.Time)
	return nil
}

func (t *door) Wait(a *storage.Act, who, text string, n number.N) error {
	if t.reminders.HasWait(a, who, text, n) {
		return nil
	}
	after := After{Numbers: []number.N{n}}
	if err := t.Wake(a, who, text, after); err != nil {
		return err
	}
	return t.Wake(a, who, "", after) // second, so the message is there first
}

func (t *door) Asked(a *storage.Act, who string) {
	if _, ok := t.reminders.Agents.Look(a, who); ok {
		t.Wake(a, who, "", After{Time: waiting.Now().Add(reminders.ForAnswer)}) // only a number can be refused
	}
}

func (t *door) Whenever(a *storage.Act, w Automation) error {
	if w.To != "" {
		if err := t.items.Known(a, w.Project, w.To); err != nil {
			return err
		}
	}
	t.automations.Whenever(a, w)
	t.items.Fill(a)
	return nil
}

func (t *door) Automations(a *storage.Act, project string) []Automation {
	return automations.Of(a, project)
}

func (t *door) Look(a *storage.Act, item number.N) (Item, bool) { return t.items.Look(a, item) }

func (t *door) List(a *storage.Act, project string) []Item {
	list := t.items.List(a, project)
	for i, item := range list {
		if item.Waits {
			continue
		}
		for _, wake := range t.reminders.Open(a, item.With) {
			numbers, at := t.waiting.Left(a, wake)
			list[i].Wake = append(list[i].Wake, numbers...)
			if first := list[i].WakeAt; !at.IsZero() && (first.IsZero() || at.Before(first)) {
				list[i].WakeAt = at
			}
		}
	}
	return list
}

func (t *door) Orders(a *storage.Act, project string) int { return t.items.Orders(a, project) }

func (t *door) SetOrders(a *storage.Act, project string, n int) error {
	return t.items.SetOrders(a, project, n)
}

func (t *door) Changed(a *storage.Act, n number.N) {
	t.waiting.Changed(a, n)
	t.automations.Changed(a, n)
	t.items.Fill(a)
}

func (t *door) Rested(a *storage.Act, agent string) { t.reminders.Rested(a, agent) }

func (t *door) Start(a *storage.Act) {
	t.waiting.Due(a)
	t.items.Fill(a)
}
