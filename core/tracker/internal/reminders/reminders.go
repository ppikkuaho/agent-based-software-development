// Package reminders knows who asked to be woken, and who was reminded of what.
package reminders

import (
	"slices"
	"time"

	"core/agents"
	"core/number"
	"core/storage"
	"core/tracker/internal/items"
)

// wake is a message that an agent gets when id no longer waits. Without Text, the
// agent is only left alone until then.
type wake struct {
	ID        number.N
	Who, Text string
	Asked     time.Time // zero in a record from before there was this field: it excuses nothing
}

// wakes has one record, the list of the open wakes, the oldest first.
var wakes = storage.Of[[]wake]("tracker", "wake")

const all = "all"

// reminded has, for an item, the Since for which its holder was reminded. Once the
// item has moved, it no longer fits.
var reminded = storage.Of[time.Time]("tracker", "reminded")

const (
	coordinator = "coordinator"
	manager     = "manager"
)

// Reminders brings its messages through Agents.
type Reminders struct {
	Agents agents.Door
	Items  items.Items
}

// Wake records that who gets text once, and gives the number under which Met is
// to be called for it.
func (r Reminders) Wake(a *storage.Act, who, text string) number.N {
	id := a.Number()
	list, _ := wakes.Get(a, all)
	wakes.Put(a, all, append(list, wake{id, who, text, time.Now()}))
	return id
}

// Met brings the message of the wake id, which is then gone. bad is empty, or the
// number that turned bad and why. A wake without a text brings none: its agent is
// looked at as after a turn, unless a turn is under way or about to come.
func (r Reminders) Met(a *storage.Act, id number.N, bad string) {
	list, _ := wakes.Get(a, all)
	i := slices.IndexFunc(list, func(w wake) bool { return w.ID == id })
	w := list[i]
	wakes.Put(a, all, slices.Delete(list, i, i+1))
	agent, _ := r.Agents.Look(a, w.Who)
	if w.Text == "" {
		if !agent.AtWork {
			r.Rested(a, w.Who)
		}
		return
	}
	r.Agents.Tell(a, agent.Project, w.Who, woken(w.Text, bad))
}

// Open gives the numbers of the wakes that who still waits for and that have a text.
func (r Reminders) Open(a *storage.Act, who string) []number.N {
	list, _ := wakes.Get(a, all)
	var open []number.N
	for _, w := range list {
		if w.Who == who && w.Text != "" {
			open = append(open, w.ID)
		}
	}
	return open
}

// Rested is called when the agent's turn has ended. What the agent had when it asked
// for a wake that is still open is left alone. It is reminded once of each other item; one
// that it was reminded of before goes to the coordinator, and from the coordinator
// to the manager, in the agent's name, so that the agent is not told and woken. The
// manager keeps his own.
func (r Reminders) Rested(a *storage.Act, agent string) {
	list, _ := wakes.Get(a, all)
	report, _ := r.Agents.Look(a, agent)
	var remind, again []number.N
	for _, item := range r.Items.Held(a, agent) {
		if slices.ContainsFunc(list, func(w wake) bool { return w.Who == agent && !w.Asked.Before(item.Since) }) {
			continue
		}
		if since, ok := reminded.Get(a, item.N); ok && since.Equal(item.Since) {
			again = append(again, item.N)
			continue
		}
		remind = append(remind, item.N)
		reminded.Put(a, item.N, item.Since) // before anybody is told: Tell may end in another Rested
	}
	next := coordinator
	if report.Role == coordinator {
		next = manager
	}
	if report.Role != manager {
		for _, n := range again {
			r.Agents.Tell(a, report.Project, next, stoppedAgain(n)) // not in the item: it is only true now
			if err := r.Items.Pass(a, n, agent, next, report.Ended, items.After{}); err != nil {
				panic("tracker: pass on what the agent has: " + err.Error())
			}
		}
	}
	if len(remind) > 0 {
		r.Agents.Tell(a, report.Project, agent, stopped(remind))
	}
}
