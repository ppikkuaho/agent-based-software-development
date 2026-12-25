// Package waiting works out when something no longer waits. Whatever waits has a
// number, and so has all that it waits for; what they are it does not know.
package waiting

import (
	"fmt"
	"slices"

	"core/number"
	"core/storage"
)

// entry is something that waits, with the numbers that are still open for it.
type entry struct {
	ID   number.N
	Left []number.N
}

// entries has one record, the list of all that waits, the oldest first. What is
// met leaves it, so it stays short.
var entries = storage.Of[[]entry]("tracker", "waiting")

const all = "all"

// Waiting is made with New.
type Waiting struct {
	look func(a *storage.Act, n number.N) (number.State, bool)
	met  func(a *storage.Act, id number.N, bad string)
}

// New needs look, which gives the state of a number, false if there is no such
// number, and met, which gets the answer: id no longer waits. bad is empty if all
// its numbers are good. Otherwise it is the first bad one, ": " and its Why.
func New(look func(a *storage.Act, n number.N) (number.State, bool),
	met func(a *storage.Act, id number.N, bad string)) Waiting {
	return Waiting{look, met}
}

// Until has id wait for these numbers, and no longer for those of an earlier
// call. The answer comes once: inside this call if all are good or one is bad
// already, otherwise inside a later Changed. So the caller records all that met
// needs before the call, and nothing after it that met may have changed. A number
// that does not exist is bad, with an empty Why: nobody would ever bring news of it.
func (w Waiting) Until(a *storage.Act, id number.N, numbers []number.N) {
	var left []number.N
	for _, n := range numbers {
		state, exists := w.look(a, n)
		if !exists || state.Is == number.Bad {
			record(a, id, nil)
			w.met(a, id, fmt.Sprintf("%d: %s", n, state.Why))
			return
		}
		if state.Is == number.Open {
			left = append(left, n)
		}
	}
	record(a, id, left)
	if len(left) == 0 {
		w.met(a, id, "")
	}
}

// Left gives the numbers that id still waits for, none if it does not wait.
func (w Waiting) Left(a *storage.Act, id number.N) []number.N {
	list, _ := entries.Get(a, all)
	for _, e := range list {
		if e.ID == id {
			return e.Left
		}
	}
	return nil
}

// Changed is called when n has news. It reads the list anew for each one that
// waits for n, because an answer may change the list: an item that ends is news
// itself, and others may be given something else to wait for.
func (w Waiting) Changed(a *storage.Act, n number.N) {
	for {
		list, _ := entries.Get(a, all)
		i := slices.IndexFunc(list, func(e entry) bool { return slices.Contains(e.Left, n) })
		if i < 0 {
			return
		}
		if state, exists := w.look(a, n); exists && state.Is == number.Open {
			return
		}
		w.Until(a, list[i].ID, list[i].Left) // n has ended, so it leaves the list
	}
}

// record puts left in the place of what id waited for. With none left, id leaves
// the list.
func record(a *storage.Act, id number.N, left []number.N) {
	list, _ := entries.Get(a, all)
	i := slices.IndexFunc(list, func(e entry) bool { return e.ID == id })
	switch {
	case i < 0 && len(left) == 0:
		return
	case i < 0:
		list = append(list, entry{id, left})
	case len(left) == 0:
		list = slices.Delete(list, i, i+1)
	default:
		list[i].Left = left
	}
	entries.Put(a, all, list)
}
