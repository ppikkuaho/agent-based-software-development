package words

import (
	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/storage"
	"core/tracker"
)

// This file gives what is known and takes more than one part to say, as facts: no
// sentence is made here. What one part knows alone, its door gives in the same way.

// numbered is what has a number: one of the three is there.
type numbered struct {
	Item   *tracker.Item
	Change *mergequeue.Report
	Run    *machines.Report
}

// lookUp gives what has the number n. False: nothing has it.
func lookUp(a *storage.Act, p Parts, n number.N) (numbered, bool) {
	if i, ok := p.Tracker.Look(a, n); ok {
		return numbered{Item: &i}, true
	}
	if c, ok := p.Queue.Look(a, n); ok {
		return numbered{Change: &c}, true
	}
	r, ok := p.Machines.Look(a, n)
	return numbered{Run: &r}, ok
}
