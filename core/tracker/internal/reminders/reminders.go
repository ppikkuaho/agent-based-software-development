// Package reminders knows who asked to be woken, and who was reminded of what.
package reminders

import (
	"slices"
	"time"

	"core/agents"
	"core/number"
	"core/storage"
	"core/tracker/internal/items"
	"core/tracker/internal/waiting"
)

// wake is a message that an agent gets when id no longer waits. Without Text, the
// agent is only left alone until then, or until End if that is not zero. Time is
// what it waits for, zero if only for numbers; records up to ac013ee have neither.
type wake struct {
	ID        number.N
	Who, Text string
	Time, End time.Time
}

// wakes has one record, the list of the open wakes, the oldest first.
var wakes = storage.Of[[]wake]("tracker", "wake")

const all = "all"

// reminded has, for an item, the Since for which its holder was reminded. Once the
// item has moved, it no longer fits.
var reminded = storage.Of[time.Time]("tracker", "reminded")

// Reminders brings its messages through Agents.
type Reminders struct {
	Agents  agents.Door
	Items   items.Items
	Waiting waiting.Waiting
}

// Wake records that who gets text once, and gives the number under which Met is
// to be called for it. One for the time at, not zero, takes over the End of one
// that is open: a later message does not move it.
func (r Reminders) Wake(a *storage.Act, who, text string, at time.Time) number.N {
	id := a.Number()
	list, _ := wakes.Get(a, all)
	end := at
	for _, w := range list {
		if w.Who == who && w.Text == "" && !w.End.IsZero() && !at.IsZero() {
			end = w.End
		}
	}
	wakes.Put(a, all, append(list, wake{id, who, text, at, end}))
	return id
}

// HasWait says whether who already waits for this message when n ends.
// Only Wait puts an untimed silent wake right after its message. Both wait
// for the same number, so they stay together until it ends.
func (r Reminders) HasWait(a *storage.Act, who, text string, n number.N) bool {
	list, _ := wakes.Get(a, all)
	for i := 1; i < len(list); i++ {
		message, silent := list[i-1], list[i]
		if silent.Who != who || silent.Text != "" || !silent.Time.IsZero() {
			continue
		}
		if message.Who != who || message.Text != text {
			continue
		}
		left, _ := r.Waiting.Left(a, silent.ID)
		if len(left) == 1 && left[0] == n {
			return true
		}
	}
	return false
}

// Met brings the message of the wake id, which is then gone. bad is empty, or the
// number that turned bad and why. A wake without a text brings none: its agent is
// looked at as after a turn, unless a turn is under way or about to come. One for a
// time then stays until Rested, so that a later message in that turn finds its End.
func (r Reminders) Met(a *storage.Act, id number.N, bad string) {
	list, _ := wakes.Get(a, all)
	i := slices.IndexFunc(list, func(w wake) bool { return w.ID == id })
	if i < 0 {
		return // Rested came first, after the time but before the clock
	}
	w := list[i]
	agent, _ := r.Agents.Look(a, w.Who)
	if w.Text == "" && !w.Time.IsZero() && agent.AtWork {
		return
	}
	wakes.Put(a, all, slices.Delete(list, i, i+1))
	if w.Text == "" {
		if !agent.AtWork {
			r.Rested(a, w.Who)
		}
		return
	}
	r.Agents.Tell(a, agent.Project, "", w.Who, woken(w.Text, bad), "")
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

// ForAnswer is how long an agent that has written to somebody is left alone: 99 of
// 100 answers come in this time.
const ForAnswer = 15 * time.Minute

// Rested is called when the agent's turn has ended. It clears away the wakes without
// a text whose time is over: only this look ends them, not the clock. While a wake without a text is
// open for the agent, it is left alone until its End. If it has asked again by then,
// it is reminded, keeps all, and is left alone until the newest wake is met; this
// does not count. Otherwise it is reminded once of each item; one that
// it was reminded of before goes to the coordinator, and from the coordinator to the
// manager, in the agent's name, so that the agent is not told and woken. The manager
// keeps his own.
func (r Reminders) Rested(a *storage.Act, agent string) {
	list, _ := wakes.Get(a, all)
	asked, now := false, waiting.Now()
	list = slices.DeleteFunc(list, func(w wake) bool {
		return w.Who == agent && w.Text == "" && !w.Time.IsZero() && !w.Time.After(now)
	})
	wakes.Put(a, all, list) // also if the agent is left alone
	for i, w := range list {
		if w.Who == agent && w.Text == "" {
			if w.End.IsZero() || w.End.After(now) {
				return
			}
			list[i].End, asked = w.Time, true
		}
	}
	wakes.Put(a, all, list)
	report, _ := r.Agents.Look(a, agent)
	var remind []number.N
	var again []items.Item
	for _, item := range r.Items.Held(a, agent) {
		if since, ok := reminded.Get(a, item.N); !asked && ok && since.Equal(item.Since) {
			again = append(again, item)
			continue
		}
		remind = append(remind, item.N)
		if !asked {
			reminded.Put(a, item.N, item.Since)
		}
	}
	next := items.Coordinator
	if report.Role == items.Coordinator {
		next = items.Manager
	}
	if report.Role != items.Manager {
		for _, item := range again {
			r.Agents.Tell(a, item.Project, "", next, stoppedAgain(item.N), "") // not in the item: it is only true now
			if err := r.Items.Pass(a, item.N, agent, next, report.Ended, items.After{}, ""); err != nil {
				panic("tracker: pass on what the agent has: " + err.Error())
			}
		}
	}
	if len(remind) > 0 {
		r.Agents.Tell(a, report.Project, "", agent, stopped(remind), "")
	}
}
