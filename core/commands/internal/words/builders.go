package words

import (
	"errors"
	"fmt"
	"strconv"

	"core/commands/internal/way"
	"core/storage"
)

var _ = command("builders", "core builders N                                so many at once in this project from now on; only for the user and the manager", builders)

func builders(p Parts, r way.Request) way.Answer {
	answer := inOneAct(setBuilders)(p, r)
	if answer.Exit == 0 {
		p.Projects.UpdateFile()
	}
	return answer
}

func setBuilders(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	if len(words) != 1 {
		return "", errForm
	}
	if !by.leads() {
		return "", errors.New("Only the user and the manager set the number of builders. Tell the manager. Nothing was done.")
	}
	n, err := strconv.Atoi(words[0])
	if err != nil {
		return "", isNo("number", words[0])
	}
	if err := p.Tracker.SetOrders(a, by.project, n); err != nil {
		return "", fmt.Errorf("%w Nothing was done.", err)
	}
	if n == 0 {
		return "Builders at once from now on: 0. None begins, not even to repair main. Whoever is at work goes on.", nil
	}
	return fmt.Sprintf("Builders at once from now on: %d.", n), nil
}
