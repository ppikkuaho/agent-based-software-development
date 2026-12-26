package words

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"core/storage"
)

var _ = textCommand("pause", func(words []string) bool { return len(words) > 0 },
	"core pause all|here                            why on stdin; here is only this project", inOneAct(pause))

func pause(a *storage.Act, p Parts, by caller, words []string, why string) (string, error) {
	project, ok := which(by, words)
	if !ok {
		return "", fmt.Errorf("Nothing is paused. For every project: core pause all. Only for %s: core pause here.", by.project)
	}
	if err := needText(why); err != nil {
		return "", err
	}
	p.Housekeeping.Pause(a, project, by.name, strings.TrimSpace(why))
	return "Paused: " + named(project), nil
}

var _ = command("resume", "core resume all|here                           each ends only its own pause", inOneAct(resume))

func resume(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	project, ok := which(by, words)
	if !ok {
		return "", fmt.Errorf("Nothing goes on. The pause of all projects ends with core resume all, that of %s alone with core resume here.", by.project)
	}
	p.Housekeeping.Resume(a, project)
	return "The pause of " + named(project) + " has ended.", nil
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

var _ = command("leave-free", "core leave-free 75|50|25|0                     how many percent of this Mac stay free", inOneAct(leaveFree))

func leaveFree(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	if len(words) != 1 || !slices.Contains([]string{"75", "50", "25", "0"}, words[0]) {
		return "", errForm
	}
	percent, _ := strconv.Atoi(words[0]) // it is one of the four
	p.Machines.LeaveFree(a, percent)
	return words[0] + " percent of this Mac stay free.", nil
}
