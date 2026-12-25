// Package automations will look out for what an item is opened for by itself. So
// far it has only the words for that.
package automations

import "time"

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
	Files   []string // once it is on main: those it touched
	Red     string   // main's output while main itself is red, otherwise empty
}
