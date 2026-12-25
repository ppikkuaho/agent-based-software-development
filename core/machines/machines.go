// Package machines knows where things run, and when this Mac is full. Nobody
// else knows which machine it is, or where a folder lies.
package machines

import (
	"time"

	"core/number"
	"core/storage"
)

// Folder is the name of a folder to work in. Only Machines knows the place.
type Folder string

// How says where a command runs.
type How int

const (
	InIt   How = iota // where the folder is, and what it changes there stays
	OnCopy            // on any machine with room, and nothing in the folder changes
)

// Report is how a run stands.
type Report struct {
	number.State
	Where  string
	Since  time.Time
	Starts int // more than one if a machine was taken back and the run made again
	Exit   int
	Output string
	Used   Used
}

// Used is what a run has cost.
type Used struct {
	Took, Processor time.Duration
	Memory          int64
}

// Door is all that the other parts know of Machines.
type Door interface {
	// Folder gives a folder of the project to work in, from commit, or from the
	// newest main if commit is empty.
	Folder(a *storage.Act, project, name, commit string) Folder

	// Run has command run in f and gives the run a number at once. News of it
	// comes through changed. If its machine is taken back, the run is made again
	// elsewhere.
	Run(a *storage.Act, f Folder, command string, how How) number.N

	// Look says of a run whether it waits and for what, where it runs and since
	// when, or how it ended, with its output. False: n is no run.
	Look(a *storage.Act, n number.N) (Report, bool)

	// Stop ends the run. All that a run has started ends with it, stopped or not.
	Stop(a *storage.Act, n number.N)

	// LeaveFree keeps 75, 50, 25 or 0 percent of this Mac free. Until it is
	// called, that is 0.
	LeaveFree(a *storage.Act, percent int)

	// Start goes on with the runs that are still open, after the program has
	// started.
	Start(a *storage.Act)
}

type door struct{}

// New makes the part. It calls changed when a run has news, inside the act that
// records it.
func New(s *storage.Store, changed func(a *storage.Act, n number.N)) Door { return door{} }

func (door) Folder(a *storage.Act, project, name, commit string) Folder {
	panic("not built yet: machines.Folder")
}

func (door) Run(a *storage.Act, f Folder, command string, how How) number.N {
	panic("not built yet: machines.Run")
}

func (door) Look(a *storage.Act, n number.N) (Report, bool) { panic("not built yet: machines.Look") }

func (door) Stop(a *storage.Act, n number.N) { panic("not built yet: machines.Stop") }

func (door) LeaveFree(a *storage.Act, percent int) { panic("not built yet: machines.LeaveFree") }

func (door) Start(a *storage.Act) { panic("not built yet: machines.Start") }
