// Package automations looks out for what an item is opened for by itself. So far
// that is only that main is red.
package automations

import (
	"fmt"
	"slices"
	"time"

	"core/number"
	"core/storage"
	"core/tracker/internal/items"
)

// Automation opens an item with Text for To, each time When is met. It is known
// by its Project and Name.
type Automation struct {
	Project, Name string
	When          When
	To, Text      string
}

// When is what an automation looks out for: either Red or Changes.
type When struct {
	Red     bool          // main is red
	Changes int           // so many changes got onto main since the last time
	In      string        // only those below this folder; "core/*" counts each folder in core/ alone; "": everything
	Latest  time.Duration // with fewer changes, this long after the first of them; 0: never
}

// Change is what the Tracker has to know of a change in the merge queue.
type Change struct {
	Project string
	OnMain  bool
	Files   []string     // once it is on main: those it touched
	Main    number.State // main itself. Bad: it is red, and Why is its output, which can be empty
}

// count is what is kept of an automation in a project.
type count struct {
	Last number.N // the item that it opened last
}

var counts = storage.Of[count]("tracker", "count")

// mainIsRed is the name of the automation that every project has from the start.
// Its items are from this name.
const mainIsRed = "main is red"

const testEngineer = "test-engineer"

// long is how long an item may wait while main stays red.
const long = 30 * time.Minute

// Automations opens items and does nothing else. Change gives a change, false if
// n is none.
type Automations struct {
	Items  items.Items
	Change func(a *storage.Act, n number.N) (Change, bool)
}

// Changed says that n has news. A number that is no change is ignored. While main
// is red, its item does not wait in silence: it goes back to whoever passed it on
// if n was to mend main, or if it has waited long, whatever for.
func (x Automations) Changed(a *storage.Act, n number.N) {
	change, ok := x.Change(a, n)
	if !ok || change.Main.Is != number.Bad {
		return
	}
	key := change.Project + "\n" + mainIsRed
	c, _ := counts.Get(a, key)
	if last, ok := x.Items.Look(a, c.Last); ok && last.State.Is == number.Open {
		waits := len(last.After.Numbers) > 0 || !last.After.Time.IsZero() || last.With == "builder" // for a place
		if slices.Contains(last.After.Numbers, n) || waits && time.Since(last.Since) >= long {
			why := fmt.Sprintf("%d: %s", n, change.Main.Why)
			if err := x.Items.Pass(a, last.N, mainIsRed, last.From, why, items.After{}); err != nil {
				panic(err) // it is open, and mainIsRed has opened it
			}
		}
		return
	}
	c.Last = x.Items.Open(a, change.Project, mainIsRed, testEngineer, red(change.Main.Why), items.After{}, true)
	counts.Put(a, key, c)
}
