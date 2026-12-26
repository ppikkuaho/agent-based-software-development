package words

import (
	"slices"
	"strconv"
	"strings"

	"core/storage"
)

var _ = textCommand("pause", always, "core pause                                     why on stdin", inOneAct(pause))

func pause(a *storage.Act, p Parts, by caller, words []string, why string) (string, error) {
	if len(words) != 0 {
		return "", errForm
	}
	if err := needText(why); err != nil {
		return "", err
	}
	p.Housekeeping.Pause(a, by.name+": "+strings.TrimSpace(why))
	return "Paused.", nil
}

var _ = command("resume", "core resume", inOneAct(resume))

func resume(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	if len(words) != 0 {
		return "", errForm
	}
	p.Housekeeping.Resume(a)
	return "Resumed.", nil
}

var _ = command("leave-free", "core leave-free 75|50|25|0                     how many percent of this Mac stay free", inOneAct(leaveFree))

func leaveFree(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	if len(words) != 1 || !slices.Contains([]string{"75", "50", "25", "0"}, words[0]) {
		return "", errForm
	}
	percent, _ := strconv.Atoi(words[0]) // it is one of the four
	p.Machines.LeaveFree(a, percent)
	return words[0] + " percent of this Mac stay free.", nil
}
