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
	"core/projects"
	"core/storage"
	"core/tracker"
)

// Parts are the doors that a command can call. Of Store only the act is used.
type Parts struct {
	Store interface {
		Act(func(*storage.Act) error) error
	}
	Machines     machines.Door
	Documents    documents.Door
	Agents       agents.Door
	Queue        mergequeue.Door
	Tracker      tracker.Door
	Housekeeping housekeeping.Door
	Projects     projects.Door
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

// slip is the error of a command whose words are not in its form. refused adds how
// the command goes.
type slip string

func (s slip) Error() string { return string(s) }

const errForm slip = "Nothing was done"

// isNo is errForm where one word is to blame.
func isNo(what, word string) error { return errForm + slip(": "+word+" is no "+what) }

// errNoName is errForm for an empty WHO, as "$WHO" gives if it is not set. To the Tracker an
// empty name means whoever is next, or nobody any more, and only the command knows that it was typed.
const errNoName = errForm + ": WHO is empty"

const length = "length of time, such as 90m or 2h"

// explained has what more than one command has in its lines, and what it means.
var explained = []struct{ word, means string }{
	{"WHO", "WHO is an agent, person, or a ROLE."},
	{"ROLE", "a ROLE is one of " + strings.Join(agents.Roles, ", ") + "."},
	{"EFFORT", "EFFORT only after builder: medium, high (default) or xhigh."},
	{"after [N...]", "after N: once N has ended well; N can be a run or a change too. If it ends badly, an item comes back to whoever passed it on, and a wake comes at once, with the reason."},
	{"[DATE]", "a DATE is 2026-12-27; a TIME is 09:40, without a DATE the next time the clock shows it"},
	{"[person]", "person at the end: the user has said so. Only the manager adds it."},
}

// help gives the lines of these commands, and what the words in them mean.
func help(names ...string) string {
	var said string
	for _, name := range names {
		said += table[name].help + "\n"
	}
	for _, e := range explained {
		if strings.Contains(said, e.word) {
			said += e.means + "\n"
		}
	}
	return said
}

// Do carries out one command. With --help as its only word it gives the lines of that
// command, and the whole list if there is no such command.
func Do(p Parts, r way.Request) way.Answer {
	if c, ok := called(r.Words); ok {
		return c.do(p, r)
	}
	if len(r.Words) > 0 && table[r.Words[0]].do != nil {
		return refused(r, errForm)
	}
	return way.Answer{Exit: 1, Text: "Nothing was done. The commands are:\n" + help(slices.Sorted(maps.Keys(table))...) +
		"Before each turn your folder goes on to the newest main, unless commits or changes of your own are in the way.\n"}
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
type caller struct {
	name, project string
	role          string // "" for the person, and for an agent that is none of ours
	isUser        bool   // what he says is the user's word; only spoken sets it
}

// elsewhere ends the answer to a command that did something in project: it names the
// project if it is not that of the caller, so that whoever typed a wrong number sees it.
func (by caller) elsewhere(project string) string {
	if project == by.project {
		return ""
	}
	return ", in the project " + project
}

// leads says if the caller is the person or the manager, who alone may do some things.
func (by caller) leads() bool {
	return by.name == tracker.Person || by.role == "manager"
}

// projectHere is the project whose folder the caller is in, or below.
func projectHere(p Parts, r way.Request) (string, error) {
	project, err := p.Projects.Of(r.Dir)
	if err != nil {
		return "", fmt.Errorf("%w Go to the project's folder and say core %s there.", err, r.Words[0])
	}
	return project, nil
}

// whoCalls takes the project of an agent from Agents. Whoever names neither himself
// nor a project is person, and the folder says which project.
func whoCalls(a *storage.Act, p Parts, r way.Request) (caller, error) {
	if r.Agent == "" && r.Project == "" {
		project, err := projectHere(p, r)
		return caller{name: tracker.Person, project: project}, err
	}
	if r.Agent == "" {
		return caller{}, errors.New("CORE_AGENT is missing: it has the name of who calls.")
	}
	if agent, ok := p.Agents.Look(a, r.Agent); ok {
		return caller{name: r.Agent, project: agent.Project, role: agent.Role}, nil
	}
	if r.Project == "" {
		return caller{}, fmt.Errorf("CORE_PROJECT is missing: %s is no agent here, so it has to name the project, by the path of its bare repository.", r.Agent)
	}
	return caller{name: r.Agent, project: r.Project}, nil
}

// act is what a command does in one act. It gets the words after the first one, and the
// text without the line breaks at its end: what is said behind it stands on the same line.
type act = func(a *storage.Act, p Parts, by caller, words []string, text string) (string, error)

// inOneAct makes a command of do. If do returns an error, nothing is recorded, and the caller reads it.
func inOneAct(do act) func(Parts, way.Request) way.Answer {
	return func(p Parts, r way.Request) way.Answer {
		var said string
		err := p.Store.Act(func(a *storage.Act) error {
			by, err := whoCalls(a, p, r)
			if err != nil {
				return err
			}
			said, err = do(a, p, by, r.Words[1:], strings.TrimRight(string(r.In), "\r\n"))
			return err
		})
		if err != nil {
			return refused(r, err)
		}
		return way.Answer{Text: line(said)}
	}
}

// forAgents is do for a command that means nothing without an agent who calls.
func forAgents(do func(Parts, way.Request) way.Answer) func(Parts, way.Request) way.Answer {
	return func(p Parts, r way.Request) way.Answer {
		if r.Agent == "" {
			return refused(r, fmt.Errorf("Nothing was done: core %s is only for agents, and CORE_AGENT, the name of one, is missing.", r.Words[0]))
		}
		return do(p, r)
	}
}

func refused(r way.Request, why error) way.Answer {
	said := line(why.Error())
	if _, ok := why.(slip); ok {
		said = why.Error() + ". This is how it goes:\n" + help(r.Words[0])
	}
	return way.Answer{Text: said, Exit: 1}
}

// nothing says what was not done because of err. Nobody says that itself.
func nothing(did string, err error) error {
	if errors.As(err, new(tracker.Nobody)) {
		return err
	}
	return fmt.Errorf("Nothing was %s: %w", did, err)
}

// line ends text with a new line, if it does not already.
func line(text string) string { return strings.TrimSuffix(text, "\n") + "\n" }
