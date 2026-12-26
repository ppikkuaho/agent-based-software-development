package words

import (
	"fmt"
	"strings"
	"time"

	"core/storage"
)

var _ = textCommand("wake", always, `core wake after [N...] [[DATE] TIME]           the message to yourself on stdin
                                               a DATE is 2026-12-27; a TIME is 09:40, without a DATE the next time the clock shows it`, forAgents(inOneAct(wake)))

func wake(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	after, err := parseAfter(words, time.Now())
	if len(words) == 0 {
		return "", errForm
	}
	if err != nil {
		return "", err
	}
	if err := needText(text); err != nil {
		return "", err
	}
	if _, ok := p.Agents.Look(a, by.name); !ok {
		return "", fmt.Errorf("%s is no agent, so nobody would get the message. Nothing was done.", by.name)
	}
	if err := p.Tracker.Wake(a, by.name, text, after); err != nil {
		return "", fmt.Errorf("Nothing was done: %w", err)
	}
	said := "You will be told once" + waits(", after ", after) + "."
	// A wake is only a message: an item waits only once it is passed.
	var with []string
	for _, i := range p.Tracker.List(a, by.project) {
		if i.With == by.name && !i.Waits {
			with = append(with, fmt.Sprint(i.N))
		}
	}
	typed := by.name + " " + strings.Join(words, " ") // core pass does not read the form of waits
	switch len(with) {
	case 0:
		return said, nil
	case 1:
		return fmt.Sprintf("%s %s is still with you. If it waits for that too, say so with: core pass %[2]s %s", said, with[0], typed), nil
	}
	return fmt.Sprintf("%s %s are still with you. If one of them waits for that too, say so with: core pass N %s", said, strings.Join(with, ", "), typed), nil
}
