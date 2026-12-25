// Package reminders knows who asked to be woken.
package reminders

import (
	"slices"

	"core/agents"
	"core/number"
	"core/storage"
)

// wake is a message that an agent gets when id no longer waits.
type wake struct {
	ID        number.N
	Who, Text string
}

// wakes has one record, the list of the open wakes, the oldest first.
var wakes = storage.Of[[]wake]("tracker", "wake")

const all = "all"

// Reminders brings its messages through Agents.
type Reminders struct{ Agents agents.Door }

// Wake records that who gets text once, and gives the number under which Met is
// to be called for it.
func (r Reminders) Wake(a *storage.Act, who, text string) number.N {
	id := a.Number()
	list, _ := wakes.Get(a, all)
	wakes.Put(a, all, append(list, wake{id, who, text}))
	return id
}

// Met brings the message of the wake id, which is then gone. bad is empty, or the
// number that turned bad and why.
func (r Reminders) Met(a *storage.Act, id number.N, bad string) {
	list, _ := wakes.Get(a, all)
	i := slices.IndexFunc(list, func(w wake) bool { return w.ID == id })
	w := list[i]
	wakes.Put(a, all, slices.Delete(list, i, i+1))
	agent, _ := r.Agents.Look(a, w.Who)
	r.Agents.Tell(a, agent.Project, w.Who, woken(w.Text, bad))
}
