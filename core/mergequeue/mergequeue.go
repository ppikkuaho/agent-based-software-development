// Package mergequeue lets only tested code onto main. Nobody else knows how
// changes are joined, ordered and checked together.
package mergequeue

import (
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

// Report is how a change stands. Good: it is on main, and Main is that commit.
// Bad: Files are in conflict, or a check failed with Output.
type Report struct {
	number.State
	Main   string
	Files  []string
	Output string
}

// Door is all that the other parts know of the merge queue.
type Door interface {
	// HandIn puts a commit in line and gives the change a number at once. News of
	// it comes through changed. The same commit again has the same number only
	// while it is still in line; otherwise it is tried anew.
	HandIn(a *storage.Act, project, commit string) number.N

	// Look says how a change stands. While main itself is red with the same check,
	// a change stays open and is tried again by itself. False: n is no change.
	Look(a *storage.Act, n number.N) (Report, bool)

	// Main says whether main itself is good or red.
	Main(a *storage.Act, project string) number.State

	// Changed is called by main.go when something that has a number has news. A
	// number that the queue does not wait for is ignored.
	Changed(a *storage.Act, n number.N)

	// Start goes on with the changes that are still in line, after the program has
	// started.
	Start(a *storage.Act)
}

type door struct{}

// New makes the part. It calls changed when a change has news, inside the act
// that records it.
func New(s *storage.Store, m machines.Door, h housekeeping.Door, changed func(a *storage.Act, n number.N)) Door {
	return door{}
}

func (door) HandIn(a *storage.Act, project, commit string) number.N {
	panic("not built yet: mergequeue.HandIn")
}

func (door) Look(a *storage.Act, n number.N) (Report, bool) { panic("not built yet: mergequeue.Look") }

func (door) Main(a *storage.Act, project string) number.State {
	panic("not built yet: mergequeue.Main")
}

func (door) Changed(a *storage.Act, n number.N) { panic("not built yet: mergequeue.Changed") }

func (door) Start(a *storage.Act) { panic("not built yet: mergequeue.Start") }
