// Package waiting works out when something no longer waits. Whatever waits has a
// number, and so has all that it waits for but a time; what they are it does not
// know.
package waiting

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"core/number"
	"core/storage"
)

// entry is something that waits, with the numbers that are still open for it, and
// the time that has to come too, if there is one.
type entry struct {
	ID   number.N
	Left []number.N
	Time time.Time
}

// entries has one record, the list of all that waits, the oldest first. What is
// met leaves it, so it stays short.
var entries = storage.Of[[]entry]("tracker", "waiting")

const all = "all"

// Now is the time that counts here. Only a test sets it.
var Now = time.Now

// wall is Now by the clock on the wall alone. The other one that Go compares by
// stands still while the Mac sleeps.
func wall() time.Time { return Now().Round(0) }

// Waiting is made with New.
type Waiting struct {
	store *storage.Store
	clock *clock
	look  func(a *storage.Act, n number.N) (number.State, bool)
	met   func(a *storage.Act, id number.N, bad string)
	start func(a *storage.Act)
}

// clock is the one timer. It changes only once an act is recorded, so one that was
// refused leaves nothing here.
type clock struct {
	sync.Mutex
	timer *time.Timer
	at    time.Time // when timer ends; zero: it does not run
}

// New needs look, which gives the state of a number, false if there is no such
// number, and met, which gets the answer: id no longer waits. bad is empty if all
// its numbers are good and its time has come. Otherwise it is the first bad one,
// ": " and its Why. The clock calls start in an act of its own when a time has come;
// start calls Due.
func New(s *storage.Store, look func(a *storage.Act, n number.N) (number.State, bool),
	met func(a *storage.Act, id number.N, bad string), start func(a *storage.Act)) Waiting {
	return Waiting{s, &clock{}, look, met, start}
}

// Refuse gives an error if one of the numbers is bad or does not exist: what waits
// for it would come straight back to the caller, who would take it for passed on.
func (w Waiting) Refuse(a *storage.Act, numbers []number.N) error {
	for _, n := range numbers {
		state, exists := w.look(a, n)
		switch {
		case !exists:
			return fmt.Errorf("there is no %d", n)
		case state.Is == number.Bad && state.Why == "":
			return fmt.Errorf("%d is bad", n)
		case state.Is == number.Bad:
			return fmt.Errorf("%d is bad (%s)", n, state.Why)
		}
	}
	return nil
}

// Until has id wait for these numbers and until at, and no longer for what an
// earlier call said. An at that is zero or has passed counts as met. The answer
// comes once: inside this call if all is met or a number is bad already, otherwise
// inside a later Changed or Due. So the caller records all that met needs before
// the call, and nothing after it that met may have changed. All numbers
// have to exist, which Refuse sees to: nobody would ever bring news of another.
func (w Waiting) Until(a *storage.Act, id number.N, numbers []number.N, at time.Time) {
	var left []number.N
	for _, n := range numbers {
		state, _ := w.look(a, n)
		if state.Is == number.Bad {
			w.End(a, id, fmt.Sprintf("%d: %s", n, state.Why))
			return
		}
		if state.Is == number.Open {
			left = append(left, n)
		}
	}
	now := wall()
	if len(left) == 0 && !at.After(now) {
		w.End(a, id, "")
		return
	}
	record(a, entry{id, left, at})
	if at.After(now) {
		w.wake(a, now, at)
	}
}

// End has id wait for nothing any more, and gives met the answer bad.
func (w Waiting) End(a *storage.Act, id number.N, bad string) {
	record(a, entry{ID: id})
	w.met(a, id, bad)
}

// Due answers all that waited only for a time that has come, and has the clock call
// start as long as a time is still to come. It is also the start: what came due
// while the program was away is met then.
func (w Waiting) Due(a *storage.Act) {
	now := wall()
	for { // anew for each one, as in Changed
		list, _ := entries.Get(a, all)
		i := slices.IndexFunc(list, func(e entry) bool { return len(e.Left) == 0 && !e.Time.After(now) })
		if i >= 0 {
			w.Until(a, list[i].ID, nil, time.Time{})
			continue
		}
		for _, e := range list {
			if e.Time.After(now) {
				w.wake(a, now, e.Time) // the earliest counts
			}
		}
		return
	}
}

// wake has the clock call start at the time at, or earlier. It waits a minute at
// most, because timers stand still while the Mac sleeps. The clock ends before Due
// looks, so whatever is recorded after that look sets it again.
func (w Waiting) wake(a *storage.Act, now, at time.Time) {
	wait := min(at.Sub(now), time.Minute)
	at = now.Add(wait)
	a.After(func() {
		c := w.clock
		c.Lock()
		defer c.Unlock()
		if !c.at.IsZero() && !at.Before(c.at) {
			return
		}
		if c.timer != nil {
			c.timer.Stop()
		}
		c.at = at
		c.timer = time.AfterFunc(wait, func() {
			c.Lock()
			c.at = time.Time{}
			c.Unlock()
			w.store.Act(func(a *storage.Act) error { w.start(a); return nil })
		})
	})
}

// Left gives the numbers and the time that id still waits for, neither if it does
// not wait. A time that has passed is left out, unless it is all that id waits for:
// then id waits until Due.
func (w Waiting) Left(a *storage.Act, id number.N) ([]number.N, time.Time) {
	list, _ := entries.Get(a, all)
	for _, e := range list {
		if e.ID == id {
			if len(e.Left) > 0 && !e.Time.After(wall()) {
				return e.Left, time.Time{}
			}
			return e.Left, e.Time
		}
	}
	return nil, time.Time{}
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
		w.Until(a, list[i].ID, list[i].Left, list[i].Time) // n has ended, so it leaves the list
	}
}

// record puts e in the place of what its ID waited for. With no numbers and no
// time, it leaves the list.
func record(a *storage.Act, e entry) {
	list, _ := entries.Get(a, all)
	i := slices.IndexFunc(list, func(old entry) bool { return old.ID == e.ID })
	ends := len(e.Left) == 0 && e.Time.IsZero()
	switch {
	case i < 0 && ends:
		return
	case i < 0:
		list = append(list, e)
	case ends:
		list = slices.Delete(list, i, i+1)
	default:
		list[i] = e
	}
	entries.Put(a, all, list)
}
