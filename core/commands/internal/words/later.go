package words

import (
	"fmt"
	"strings"
	"time"

	"core/storage"
)

var _ = command("wake", `core wake after [N...] [[DATE] TIME]           the message to yourself on stdin
                                               a DATE is 2026-12-27; a TIME is 09:40, without a DATE the next time the clock shows it`, inOneAct(wake))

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
	for _, n := range after.Numbers {
		if item, _ := p.Tracker.Look(a, n); item.With == by.name && !item.Waits {
			return "", fmt.Errorf("Nothing was done: %d is with you", n) // it would wait for itself
		}
	}
	if err := p.Tracker.Wake(a, by.name, text, after); err != nil {
		return "", fmt.Errorf("Nothing was done: %w", err)
	}
	return "You will be told once" + waits(", after ", after) + ".", nil
}

// parseTime reads `[DATE] TIME`. A TIME alone is the next time after now that the
// clock shows it. A DATE that has passed is a slip, often in the year.
func parseTime(words []string, now time.Time) (time.Time, error) {
	if len(words) == 2 {
		if t, err := time.ParseInLocation("2006-01-02 15:04", strings.Join(words, " "), now.Location()); err == nil {
			if !t.After(now) {
				return t, fmt.Errorf("%s has passed, it is %s. Nothing was done.", strings.Join(words, " "), now.Format("2006-01-02 15:04"))
			}
			return t, nil
		}
		return time.Time{}, errForm
	}
	clock, err := time.Parse("15:04", words[0])
	if len(words) != 1 || err != nil {
		return time.Time{}, errForm
	}
	day := now.Day()
	for {
		t := time.Date(now.Year(), now.Month(), day, clock.Hour(), clock.Minute(), 0, 0, now.Location())
		if t.After(now) {
			return t, nil
		}
		day++
	}
}
