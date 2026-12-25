// Package agents starts agents, continues them and brings them messages. Nobody
// else knows which program or model an agent is, or how it goes on after a break.
package agents

import (
	"time"

	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

// Report is how an agent stands: its role, at work or at rest, since when, and
// how its last turn ended.
type Report struct {
	Project string
	Role    string // the role with which the agent was started, for example "coordinator" or "builder"
	AtWork  bool
	Waiting bool // a message is there that the agent has not heard yet
	Since   time.Time
	Ended   string
	Folder  machines.Folder
}

// Door is all that the other parts know of Agents.
type Door interface {
	// Tell brings a message, between two commands or by waking the agent. who is
	// an agent or a role: "builder" gets a new agent, "coordinator" the one there
	// is. It gives the agent that has the message. If who is neither a role nor
	// an agent, it gives "" and records nothing.
	Tell(a *storage.Act, project, who, text string) (agent string)

	// Look says how an agent stands. False: there is no such agent.
	Look(a *storage.Act, agent string) (Report, bool)

	// Changed is called by main.go when something that has a number has news. A
	// number that is no turn of an agent is ignored.
	Changed(a *storage.Act, n number.N)

	// Start goes on with the turns and messages that are still open, after the
	// program has started: the same conversation, the same order.
	Start(a *storage.Act)
}

type door struct{}

// New makes the part. env is what every agent's commands get so that they reach
// this program: CORE_HOME, and PATH with the folder of the running program in
// front. It calls rested when an agent's turn has ended, inside the act that
// records it.
func New(s *storage.Store, m machines.Door, d documents.Door, h housekeeping.Door, env []string,
	rested func(a *storage.Act, agent string)) Door {
	return door{}
}

func (door) Tell(a *storage.Act, project, who, text string) (agent string) {
	panic("not built yet: agents.Tell")
}

func (door) Look(a *storage.Act, agent string) (Report, bool) { panic("not built yet: agents.Look") }

func (door) Changed(a *storage.Act, n number.N) { panic("not built yet: agents.Changed") }

func (door) Start(a *storage.Act) { panic("not built yet: agents.Start") }
