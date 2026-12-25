// Package automations looks out for what an item is opened for by itself:
// that main is red, or that so many changes got onto main.
package automations

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"core/number"
	"core/storage"
	"core/tracker/internal/items"
	"core/tracker/internal/waiting"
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

// automations has one record for each project and name. One without To is gone.
var automations = storage.Of[Automation]("tracker", "automation")

// count is what is kept of an automation, for changes in each folder alone.
type count struct {
	Last number.N // the item that it opened last

	// Only for changes. ID is what waits in internal/waiting, for the time or for
	// the end of Last.
	ID                    number.N
	Project, Name, Folder string
	Changes               []number.N // since the last item
	First                 time.Time  // when the first of them came
}

func (c count) key() string { return c.Project + "\n" + c.Name + "\n" + c.Folder }

var counts = storage.Of[count]("tracker", "count")

// counted has every change that has got onto main, so that none counts twice.
var counted = storage.Of[bool]("tracker", "counted")

// mainIsRed is the name of the automation that every project has from the start.
// Its items are from this name.
const mainIsRed = "main is red"

const testEngineer = "test-engineer"

// long is how long an item may wait while main stays red.
const long = 30 * time.Minute

// Automations opens items and does nothing else. Change gives a change, false if
// n is none.
type Automations struct {
	Items   items.Items
	Waiting waiting.Waiting
	Change  func(a *storage.Act, n number.N) (Change, bool)
}

// Whenever puts w in the place of the one with its name. What was counted goes on
// counting if w counts in the same folder, and is forgotten otherwise.
func (x Automations) Whenever(a *storage.Act, w Automation) {
	automations.Put(a, w.Project+"\n"+w.Name, w)
	for _, c := range counts.All(a) {
		if c.Project == w.Project && c.Name == w.Name {
			x.due(a, c)
		}
	}
}

// of gives the automations of the project, with the one that comes with the program.
func of(a *storage.Act, project string) []Automation {
	list := []Automation{{Project: project, Name: mainIsRed, When: When{Red: true}, To: testEngineer, Text: red}}
	for _, w := range automations.All(a) {
		if w.Project != project {
			continue
		}
		if w.Name == mainIsRed {
			list = list[1:] // it is still the first
		}
		list = append(list, w)
	}
	return slices.DeleteFunc(list, func(w Automation) bool { return w.To == "" })
}

// Changed says that n has news. A number that is no change is ignored.
func (x Automations) Changed(a *storage.Act, n number.N) {
	change, ok := x.Change(a, n)
	if !ok {
		return
	}
	before, _ := counted.Get(a, n)
	isNew := change.OnMain && !before
	if isNew {
		counted.Put(a, n, true)
	}
	for _, w := range of(a, change.Project) {
		if w.When.Red && change.Main.Is == number.Bad {
			x.red(a, w, n, change.Main.Why)
		}
		if w.When.Changes > 0 && isNew {
			x.count(a, w, n, change.Files)
		}
	}
}

// red opens the item with main's output, unless the last one is still open. That one
// does not wait in silence: it goes back to whoever passed it on if n was to mend
// main, or if it has waited long, whatever for.
func (x Automations) red(a *storage.Act, w Automation, n number.N, output string) {
	key := w.Project + "\n" + w.Name
	c, _ := counts.Get(a, key)
	if last, ok := x.Items.Look(a, c.Last); ok && last.State.Is == number.Open {
		waits := len(last.After.Numbers) > 0 || !last.After.Time.IsZero() || last.With == "builder" // for a place
		if slices.Contains(last.After.Numbers, n) || waits && time.Since(last.Since) >= long {
			why := fmt.Sprintf("%d: %s", n, output)
			if err := x.Items.Pass(a, last.N, w.Name, last.From, why, items.After{}); err != nil {
				panic(err) // it is open, and w has opened it
			}
		}
		return
	}
	c.Last = x.Items.Open(a, w.Project, w.Name, w.To, withOutput(w.Text, output), items.After{}, true)
	counts.Put(a, key, c)
}

// count notes the change n once in each folder that w looks at and that n touched.
func (x Automations) count(a *storage.Act, w Automation, n number.N, files []string) {
	var folders []string
	for _, file := range files {
		if folder, ok := within(w.When.In, file); ok && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		c := count{Project: w.Project, Name: w.Name, Folder: folder}
		if old, ok := counts.Get(a, c.key()); ok {
			c = old
		} else {
			c.ID = a.Number()
		}
		if len(c.Changes) == 0 {
			c.First = waiting.Now().Round(0)
		}
		c.Changes = append(c.Changes, n)
		counts.Put(a, c.key(), c)
		x.due(a, c)
	}
}

// Met is called when id no longer waits. False: id is no count.
func (x Automations) Met(a *storage.Act, id number.N) bool {
	all := counts.All(a)
	i := slices.IndexFunc(all, func(c count) bool { return c.ID == id })
	if i < 0 {
		return false
	}
	x.due(a, all[i])
	return true
}

// due opens the item of c if it is time, or else has c wait for what is missing.
// It works all out anew, so a wait that no longer fits does no harm.
func (x Automations) due(a *storage.Act, c count) {
	if len(c.Changes) == 0 {
		return
	}
	w, _ := automations.Get(a, c.Project+"\n"+c.Name)
	folder, ok := within(w.When.In, c.Folder+"/")
	latest := c.First.Add(w.When.Latest)
	switch {
	case w.To == "" || w.When.Changes == 0 || !ok || folder != c.Folder: // gone or replaced
		c.Changes = nil
		counts.Put(a, c.key(), c)
	case len(c.Changes) < w.When.Changes && w.When.Latest == 0:
		// Only another change helps. Until would be met at once.
	case len(c.Changes) < w.When.Changes && latest.After(waiting.Now()):
		x.Waiting.Until(a, c.ID, nil, latest)
	case x.open(a, c.Last):
		x.Waiting.Until(a, c.ID, []number.N{c.Last}, time.Time{})
	default:
		c.Last = x.Items.Open(a, w.Project, w.Name, w.To, withChanges(w.Text, c.Folder, c.Changes), items.After{}, false)
		c.Changes = nil
		counts.Put(a, c.key(), c)
	}
}

func (x Automations) open(a *storage.Act, item number.N) bool {
	last, ok := x.Items.Look(a, item)
	return ok && last.State.Is == number.Open
}

// within gives the folder that counts for a file, if in looks at it: as many names
// of its path as in has. "*" in place of one is any name.
func within(in, file string) (folder string, ok bool) {
	if in == "" {
		return "", true
	}
	wanted, names := strings.Split(in, "/"), strings.Split(file, "/")
	if len(names) <= len(wanted) {
		return "", false
	}
	for i, name := range wanted {
		if name != "*" && name != names[i] {
			return "", false
		}
	}
	return strings.Join(names[:len(wanted)], "/"), true
}
