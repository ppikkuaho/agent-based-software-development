// Package agents starts agents, continues them and brings them messages. Nobody
// else knows which program or model an agent is, or how it goes on after a break.
package agents

import (
	"core/agents/internal/beginning"
	"core/agents/internal/crew"
	"core/agents/internal/turn"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

// Effort is the choice for a new builder. Valid accepts medium, high and xhigh.
// For gives the choice or its default (high) for builder, empty for other roles.
type Effort = turn.Effort

// Report is how an agent stands: its role, at work or at rest, since when, and
// how its last turn ended. At work, it has a turn or is about to have one.
type Report = crew.Report

// EndOfMessage is the line that ends a message from one agent to another.
const EndOfMessage = beginning.EndOfMessage

// Person is the name of the person, as by of Tell and wherever else an agent can stand.
const Person = crew.Person

// Roles has the names of the roles that come with the program. A project can add others.
var Roles = turn.Names

// Door is all that the other parts know of Agents.
type Door interface {
	// Tell brings a message, between two commands or by waking the agent. who is
	// an agent or a role. Of manager, planner, architect, coordinator, qa-lead and
	// test-architect a project has one agent, made with the first message; any other
	// role, such as "builder", gets a new agent each time. It gives the agent that
	// has the message. If nobody is found by Knows, it gives "" and records nothing.
	// An agent's conversation begins with the text of its role, also
	// one that the project has written, and in it, before its "## Files", the text
	// "every role". Behind them a new agent has in full the files that its role and its
	// order name below "## Files"; a text of Documents goes before a file of that name.
	// The manager's conversation begins also with the charter and the current work, and
	// it hears of every edit there that is not its own, without being woken for it.
	// Of those six roles an agent also hears a new text of its role in this way, in full;
	// any other agent keeps the one it began with.
	// by is who says it: an agent or Person; anything else, such as "", is the program
	// itself. In a pause no turn begins, but for one: what the person says to the agent
	// with whom he can Talk begins its turn, and that brings it all that waits for it.
	// Only a new builder takes effort. Look gives its fixed Effort; for others it is empty.
	// Tell only records. It calls nobody back within the act.
	Tell(a *storage.Act, project, by, who, text string, effort Effort) (agent string)

	// Knows says whether who is an agent, of whatever project, or a role that this project
	// has: whom Tell reaches.
	Knows(a *storage.Act, project, who string) bool

	// Look says how an agent stands. False: there is no such agent.
	Look(a *storage.Act, agent string) (Report, bool)

	// Talk lets the person talk with the agent of that role, which is made if there
	// is none. attach is the command line that takes over the person's terminal; it
	// waits until the conversation is there. False: the person cannot talk with that
	// role; today that is every role but the manager.
	Talk(a *storage.Act, project, role string) (attach []string, ok bool)

	// Changed is called by main.go when something that has a number has news. A
	// number that is no turn of an agent is ignored.
	Changed(a *storage.Act, n number.N)

	// Start goes on with the turns and messages that are still open, after the
	// program has started: the same conversation, the same order.
	Start(a *storage.Act)
}

// New makes the part. env is what every agent's commands get so that they reach
// this program: CORE_HOME, and PATH with the folder of the running program in
// front. It calls rested when an agent's turn has ended, inside the act that
// records it.
func New(s *storage.Store, m machines.Door, d documents.Door, h housekeeping.Door, env []string,
	rested func(a *storage.Act, agent string)) Door {
	return crew.New(s, m, d, h, env, rested)
}
