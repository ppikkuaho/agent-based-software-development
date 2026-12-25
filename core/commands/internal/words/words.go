// Package words knows what each command means and which doors it calls.
package words

import (
	"errors"
	"fmt"
	"strings"

	"core/agents"
	"core/commands/internal/way"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/mergequeue"
	"core/storage"
	"core/tracker"
)

// Parts are the doors that a command can call. Of Store only the act is used.
type Parts struct {
	Store        *storage.Store
	Machines     machines.Door
	Documents    documents.Door
	Agents       agents.Door
	Queue        mergequeue.Door
	Tracker      tracker.Door
	Housekeeping housekeeping.Door

	// Project gives the project whose folder of the person is folder or lies above
	// it. folder is absolute. "": there is none.
	Project func(folder string) string
}

// table has every command. The short ones are one act each; the others see to
// their acts themselves.
var table = map[string]func(Parts, way.Request) way.Answer{
	"open":    inOneAct(open),
	"pass":    inOneAct(pass),
	"change":  inOneAct(change),
	"tell":    inOneAct(tell),
	"list":    inOneAct(list),
	"read":    inOneAct(read),
	"run":     run,
	"hand-in": handIn,
}

// errForm is the answer to words that are no command.
var errForm = errors.New(`Nothing was done. The commands are:
core open WHO [after N...]                     the text of the order on stdin
core pass N WHO|done|dropped [after N...]      a text on stdin, if there is something to say
core change N                                  the new text on stdin
core tell WHO                                  the message on stdin
core list
core read N|NAME
core run 'COMMAND'
core run stop N
core hand-in [N]                               the report on stdin
WHO is an agent, a role or person.`)

// Do carries out one command.
func Do(p Parts, r way.Request) way.Answer {
	if len(r.Words) > 0 {
		if do, ok := table[r.Words[0]]; ok {
			return do(p, r)
		}
	}
	return refused(errForm)
}

// caller is who calls, and for which project.
type caller struct{ name, project string }

// whoCalls takes the project of an agent from Agents. Somebody outside names it.
func whoCalls(a *storage.Act, p Parts, r way.Request) (caller, error) {
	if r.Agent == "" {
		return caller{}, errors.New("CORE_AGENT is missing: it has the name of who calls.")
	}
	if agent, ok := p.Agents.Look(a, r.Agent); ok {
		return caller{r.Agent, agent.Project}, nil
	}
	if r.Project == "" {
		return caller{}, fmt.Errorf("CORE_PROJECT is missing: %s is no agent here, so it has to name the project, by the path of its bare repository.", r.Agent)
	}
	return caller{r.Agent, r.Project}, nil
}

// inOneAct makes a command of do, which gets the words after the first one and
// the text. If do returns an error, nothing is recorded, and the caller reads it.
func inOneAct(do func(a *storage.Act, p Parts, by caller, words []string, text string) (string, error)) func(Parts, way.Request) way.Answer {
	return func(p Parts, r way.Request) way.Answer {
		var said string
		err := p.Store.Act(func(a *storage.Act) error {
			by, err := whoCalls(a, p, r)
			if err != nil {
				return err
			}
			said, err = do(a, p, by, r.Words[1:], string(r.In))
			return err
		})
		if err != nil {
			return refused(err)
		}
		return way.Answer{Text: line(said)}
	}
}

func refused(why error) way.Answer { return way.Answer{Text: line(why.Error()), Exit: 1} }

// line ends text with a new line, if it does not already.
func line(text string) string { return strings.TrimSuffix(text, "\n") + "\n" }
