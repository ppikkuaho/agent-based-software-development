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

	// Enter makes folder a project: fill gets the path for its repository, and after
	// it the entry is written. Before fill it returns an error if name is a project
	// already, or if the entries cannot be understood. If fill returns one, nothing is written.
	Enter func(name, folder string, fill func(repository string) error) error
}

// table has every command. Each enters itself, with command above its function.
var table = map[string]entry{}

type entry struct {
	help string // its lines in the list of commands
	do   func(Parts, way.Request) way.Answer
	text func(words []string) bool // if a text on stdin belongs to the words after the name; nil: never
}

// command makes name a command to which no text belongs. It is called as
// `var _ = command(...)`, so that a new command is one new file and no list has to
// be changed for it.
func command(name, help string, do func(Parts, way.Request) way.Answer) bool {
	table[name] = entry{help: help, do: do}
	return true
}

// textCommand is command for one to which a text belongs, if text says so.
func textCommand(name string, text func(words []string) bool, help string, do func(Parts, way.Request) way.Answer) bool {
	table[name] = entry{help, do, text}
	return true
}

func always([]string) bool { return true }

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
		"Before each turn your folder goes on to the newest main, unless commits or changes of your own are in the way."
}

// Do carries out one command. With --help as its only word it gives the list.
func Do(p Parts, r way.Request) way.Answer {
	if c, ok := called(r.Words); ok {
		return c.do(p, r)
	}
	return refused(errForm)
}

// TakesText says if a text on stdin belongs to words.
func TakesText(words []string) bool {
	c, _ := called(words)
	return c.text != nil && c.text(words[1:])
}

func called(words []string) (c entry, ok bool) {
	if len(words) > 0 && !slices.Equal(words[1:], []string{"--help"}) {
		c, ok = table[words[0]]
	}
	return c, ok
}

// caller is who calls, and for which project.
type caller struct{ name, project string }

// elsewhere ends the answer to a command that did something in project: it names the
// project if it is not that of the caller, so that whoever typed a wrong number sees it.
func (by caller) elsewhere(project string) string {
	if project == by.project {
		return ""
	}
	return ", in the project " + project
}

// projectHere is the project whose folder the caller is in, or below.
func projectHere(p Parts, r way.Request) (string, error) {
	if project := p.Project(r.Dir); project != "" {
		return project, nil
	}
	return "", fmt.Errorf("%s belongs to no project. Go to the project's folder and say core %s there.", r.Dir, r.Words[0])
}

// whoCalls takes the project of an agent from Agents. Whoever names neither himself
// nor a project is person, and the folder says which project.
func whoCalls(a *storage.Act, p Parts, r way.Request) (caller, error) {
	if r.Agent == "" && r.Project == "" {
		project, err := projectHere(p, r)
		return caller{tracker.Person, project}, err
	}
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

// forAgents is do for a command that means nothing without an agent who calls.
func forAgents(do func(Parts, way.Request) way.Answer) func(Parts, way.Request) way.Answer {
	return func(p Parts, r way.Request) way.Answer {
		if r.Agent == "" {
			return refused(fmt.Errorf("Nothing was done: core %s is only for agents, and CORE_AGENT, the name of one, is missing.", r.Words[0]))
		}
		return do(p, r)
	}
}

func refused(why error) way.Answer { return way.Answer{Text: line(why.Error()), Exit: 1} }

// line ends text with a new line, if it does not already.
func line(text string) string { return strings.TrimSuffix(text, "\n") + "\n" }
