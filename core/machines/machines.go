// Package machines knows where things run, and when this Mac is full. Nobody
// else knows which machine it is, or where a folder lies.
package machines

import (
	"fmt"
	"time"

	"core/machines/internal/box"
	"core/machines/internal/holder"
	"core/machines/internal/runs"
	"core/number"
	"core/storage"
)

// Folder is the name of a folder to work in. Only Machines knows the place.
type Folder = runs.Folder

// How says where a command runs.
type How = runs.How

const (
	InIt   = runs.InIt   // where the folder is, and what it changes there stays
	OnCopy = runs.OnCopy // on any machine with room, and nothing in the folder changes
	Check  = runs.Check  // on a copy of the commit that the folder was given, before all others; only the merge queue says it
)

// Report is how a run stands. Unsaved is true only for an OnCopy run whose
// copy has not been saved. It is always false for Check and InIt.
type Report = runs.Report

// Used is what a run has cost.
type Used = holder.Used

// Free is how much of this Mac stays free, and who has set that.
type Free = runs.Free

// Projects is what Machines asks about them, through main.go.
type Projects = box.Projects

// Door is all that the other parts know of Machines.
type Door interface {
	// Folder gives the same folder for the same project and name. The first call
	// decides where it starts, even before it is made: at commit, or at the newest
	// main if commit is empty. For another commit use another name.
	// The folder is a clone without a branch main.
	// git fetch there brings the newest main as origin/main, also during a run, and
	// git push leads nowhere, so no work in it moves the project's main.
	Folder(a *storage.Act, project, name, commit string) Folder

	// Run accepts command for f and returns a run number at once. For OnCopy,
	// Machines saves f as a commit only after the act, before seeking a place.
	// Leave f unchanged while Status shows an open, Unsaved run unless you
	// call Stop. Every retry uses the same commit. Check uses the commit given
	// to Folder from the start.
	//
	// News comes through changed. The pool can take a place back at any moment: a copy
	// then begins anew elsewhere, with its whole limit. That is limit, or what
	// the project says if limit is 0. A run with a limit of its own never runs on
	// this Mac. One that may last longer than five minutes, whoever set the limit, keeps
	// no check from a place for longer than others do. Projects take turns: the one with
	// the fewest copies under way is next. A copy on this Mac is kept in a box, as Box says,
	// whose own places are the copy and the HOME of its project's copies; a run InIt is in none. A run InIt has no limit. Before it the newest main is there as origin/main, and f
	// goes on to it, unless Git refuses because of commits or changes in f.
	Run(a *storage.Act, f Folder, command string, how How, limit time.Duration) number.N

	// Box gives the words that go before a command in f, so that it, and all that it starts,
	// reaches only f, the places own, and what is open to its project or to all. It asks
	// anew each time what the user has set. None: they have set nothing, or this is no Mac.
	Box(a *storage.Act, f Folder, own ...string) []string

	// BoxAt gives the words that go before a command of our own in folder, where an agent of
	// the project works: it goes by what stands there, and reaches only the clone that folder
	// lies in, and what Box opens. Outside an act.
	BoxAt(project, folder string) []string

	// BoxStands says in one line whether the box is on and holds, or what is wrong with its
	// setting. It starts a program to see that, so nobody calls it in an act.
	BoxStands() string

	// Look says of a run which project it is of, whether it waits and for what, where
	// it runs and since when, or how it ended, with its output. False: n is no run.
	Look(a *storage.Act, n number.N) (Report, bool)

	// Status gives the same report as Look without reading the run's output.
	// Output is always empty, even when the run has ended. False: n is no run.
	Status(a *storage.Act, n number.N) (Report, bool)

	// Stop ends the run. If Status in this act says Unsaved, the command will
	// never start, even if saving the copy takes longer. If the run does not
	// end well, its report says "stopped". When a copy has ended, stopped or not,
	// nothing of it goes on; on this Mac only what it has put into a process group
	// of its own and that works outside its folder does.
	// What a turn leaves running in a process group of its own goes on, and is meant to.
	Stop(a *storage.Act, n number.N)

	// LeaveFree keeps 75, 50, 25 or 0 percent of this Mac free, and records who has set
	// it and whether that was the user. Until it is called, that is 0. It holds for
	// copies that have not begun; no turn waits for it. Who may change it, the caller decides.
	LeaveFree(a *storage.Act, percent int, by string, byUser bool)

	// Free says how much of this Mac stays free, and by whom it was set.
	Free(a *storage.Act) Free

	// Start goes on with the runs that are still open, after the program has
	// started.
	Start(a *storage.Act)
}

type door struct{ *runs.Runs }

// New makes the part. It calls changed when a run has ended, inside the act that
// records it. A setting of the machines that cannot be read ends the program.
func New(s *storage.Store, projects Projects, changed func(a *storage.Act, n number.N)) Door {
	r, err := runs.New(s, projects, changed)
	if err != nil {
		panic(fmt.Sprint("machines: ", err))
	}
	return door{r}
}
