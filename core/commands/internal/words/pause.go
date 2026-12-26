package words

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"core/storage"
	"core/tracker"
)

var _ = textCommand("pause", func(words []string) bool { return len(words) > 0 },
	"core pause all|here [person]                   why on stdin; here is only this project\n"+
		"                                               person: the user has said so; only the manager may add it, here and below", inOneAct(spoken(pause)))

func pause(a *storage.Act, p Parts, by caller, words []string, why string) (string, error) {
	project, ok := which(by, words)
	if !ok {
		return "", fmt.Errorf("Nothing is paused. For every project: core pause all. Only for %s: core pause here.", by.project)
	}
	if err := needText(why); err != nil {
		return "", err
	}
	said := "Paused: " + named(project)
	if is, _ := p.Housekeeping.PauseOf(a, project); is.ByUser && !by.isUser {
		said = "Nothing has changed, it is paused already. " + paused(is) + is.Why
	} else {
		p.Housekeeping.Pause(a, project, by.name, by.isUser, strings.TrimSpace(why))
	}
	return said + by.ifSaid("pause", words), nil
}

var _ = textCommand("resume", func(words []string) bool { return len(words) > 1 },
	"core resume all|here [person]                  each ends only its own pause; with person, the user's words on stdin", inOneAct(spoken(resume)))

func resume(a *storage.Act, p Parts, by caller, words []string, said string) (string, error) {
	project, ok := which(by, words)
	if !ok {
		return "", fmt.Errorf("Nothing goes on. The pause of all projects ends with core resume all, that of %s alone with core resume here.", by.project)
	}
	if by.isUser && by.name != tracker.Person && strings.TrimSpace(said) == "" {
		return "", errors.New("The user's words on stdin are missing. Nothing was done.")
	}
	if is, _ := p.Housekeeping.PauseOf(a, project); is.ByUser && !by.isUser {
		return "", onlyTheirs(is.Since, is.Why, by.ifSaid("resume", words))
	}
	p.Housekeeping.Resume(a, project, strings.TrimSpace(said))
	return "The pause of " + named(project) + " has ended.", nil
}

// spoken takes the word person off the end of the words for do, and says in by whether this
// is the user's word: they call, or the manager says so, who alone speaks with them.
func spoken(do act) act {
	return func(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
		by.isUser = by.name == tracker.Person
		if last := len(words) - 1; last > 0 && words[last] == tracker.Person {
			if !by.isUser && by.role != "manager" {
				return "", errors.New("Only the manager can say that something is the user's word. Tell the manager. Nothing was done.")
			}
			words, by.isUser = words[:last], true
		}
		return do(a, p, by, words, text)
	}
}

// onlyTheirs refuses an agent who would undo what the user has set, and says what that is.
func onlyTheirs(since time.Time, what, ifSaid string) error {
	return fmt.Errorf("Nothing was done. The user has set this, on %s: %s\nOnly their word ends it, also for a repair.%s",
		when(since), what, cmp.Or(ifSaid, " Tell the manager what you need it for."))
}

// ifSaid shows the manager how to say that a command is the user's word, if he has not; "" for others.
func (by caller) ifSaid(command string, words []string) string {
	if by.isUser || by.role != "manager" {
		return ""
	}
	return "\nIf the user has said so: core " + command + " " + words[0] + " " + tracker.Person
}

// which is the project that a pause is for, "" for all. False: the words do not say it,
// and whoever meant one project must not stop all.
func which(by caller, words []string) (project string, ok bool) {
	here := slices.Equal(words, []string{"here"})
	if here {
		project = by.project
	}
	return project, here || slices.Equal(words, []string{"all"})
}

// named is how an answer calls the project of a pause.
func named(project string) string { return cmp.Or(project, "all projects") }

var _ = command("leave-free", "core leave-free 75|50|25|0 [person]            how many percent of this Mac stay free", inOneAct(spoken(leaveFree)))

func leaveFree(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	if len(words) != 1 || !slices.Contains([]string{"75", "50", "25", "0"}, words[0]) {
		return "", errForm
	}
	if is := p.Machines.Free(a); is.ByUser && !by.isUser {
		return "", onlyTheirs(is.Since, fmt.Sprintf("%d percent of this Mac stay free.", is.Percent), by.ifSaid("leave-free", words))
	}
	percent, _ := strconv.Atoi(words[0]) // it is one of the four
	p.Machines.LeaveFree(a, percent, by.name, by.isUser)
	return words[0] + " percent of this Mac stay free.", nil
}
