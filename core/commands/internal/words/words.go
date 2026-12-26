// Package words knows what each command means and which doors it calls.
package words

import (
	"errors"
	"fmt"
	"maps"
	"slices"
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

// table has every command. Each enters itself, with command above its function.
var table = map[string]entry{}

type entry struct {
	help string // its lines in the list of commands
	do   func(Parts, way.Request) way.Answer
}

// command makes name a command. It is called as `var _ = command(...)`, so that a
// new command is one new file and no list has to be changed for it.
func command(name, help string, do func(Parts, way.Request) way.Answer) bool {
	table[name] = entry{help, do}
	return true
}

// errForm is the answer to words that are no command. It is put together only when
// it is read, because the commands enter themselves one after the other.
var errForm form

type form struct{}

func (form) Error() string {
	said := "Nothing was done. The commands are:\n"
	for _, name := range slices.Sorted(maps.Keys(table)) {
		said += table[name].help + "\n"
	}
	return said + "WHO is an agent, person, or one of the roles " + strings.Join(agents.Roles, ", ") + ".\n" +
		"Before each turn your folder goes on to the newest main, called origin/main there, unless commits or changes of your own are in the way."
}

// Do carries out one command. With --help as its only word it gives the list.
func Do(p Parts, r way.Request) way.Answer {
	if len(r.Words) > 0 && !slices.Equal(r.Words[1:], []string{"--help"}) {
		if c, ok := table[r.Words[0]]; ok {
			return c.do(p, r)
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
