// Package mergequeue lets only tested code onto main. Nobody else knows how
// changes are joined, ordered and checked together.
package mergequeue

import (
	"core/housekeeping"
	"core/machines"
	"core/mergequeue/internal/line"
	"core/mergequeue/internal/repository"
	"core/number"
	"core/storage"
)

// Report is how a change stands. Good: it is on main, and Main is the commit that
// was checked and has it, the same for all that were checked together. Files are
// then those that it touched itself, and empty before. Bad: Why names the files in
// conflict, says that the change was taken back, names the dropped order whose work it
// has and the way out, or has the check that failed and how it ended in its first line,
// and its output below. Open: Why is what its check
// or main keeps it waiting for, if anything does. Project is the one it was handed in
// for, however it stands.
type Report = line.Report

// Uncommitted is the error of Take for a folder in which something is not committed.
// As a string it is the lines of git status that name it.
type Uncommitted = repository.Uncommitted

// Door is all that the other parts know of the merge queue.
type Door interface {
	// Take gives the commit of folder, if everything there is in it, and keeps it in
	// the project's repository. The folder can be any that is one of Git's. If something
	// is not committed the error is Uncommitted, otherwise it has Git's words; nothing
	// is kept then. It is slow, so it is called outside an act.
	Take(project, folder string) (commit string, err error)

	// HandIn puts a commit that Take has given in line and gives the change a number at once. News of
	// it comes through changed. The same commit again has the same number only
	// while it is still in line; otherwise it is tried anew. The news that a change
	// is good comes once. item is what it is handed in for, a number and nothing more;
	// a change can be handed in for several.
	HandIn(a *storage.Act, project, commit string, item number.N) number.N

	// Withdraw keeps off main all that was handed in for item and is not there yet. What is
	// in line is bad at once, also in a pause, and has news. A later change that has such a
	// commit below it is refused, until that commit is handed in anew. One that was handed in
	// for another item too stays as it is until the last of them is withdrawn.
	// It gives the last change handed in for item that was not bad before, and Look says
	// what has become of it: bad, on main already, or still open for another item. False:
	// there is none. If Git is just moving main, a change can be bad first and then good.
	Withdraw(a *storage.Act, item number.N) (change number.N, there bool)

	// Look says how a change stands. While its check waits for a place, Why begins with
	// the reason that Machines gives. While it waits because of main, as Main says, a
	// change stays open and is tried again by itself. False: n is no change.
	Look(a *storage.Act, n number.N) (Report, bool)

	// Main is bad while a change waits because of main itself: main fails the same
	// check, or Git cannot read it or refuses to move it. Why is how main's check
	// ended, with its output, or Git's words. It is so already inside the changed that tells of it. Otherwise it
	// is good, also if main is red and nobody waits.
	Main(a *storage.Act, project string) number.State

	// Changed is called by main.go when something that has a number has news. A
	// number that the queue does not wait for is ignored.
	Changed(a *storage.Act, n number.N)

	// Start goes on with the changes that are still in line, after the program has
	// started.
	Start(a *storage.Act)
}

// New makes the part. It calls changed when a change has news, inside the act
// that records it. folder gives the person's own folder of a project, which
// follows main, or says why there is none now, and nothing follows.
func New(s *storage.Store, m machines.Door, h housekeeping.Door, changed func(a *storage.Act, n number.N),
	folder func(project string) (string, error)) Door {
	return line.New(s, m, h, changed, folder)
}
