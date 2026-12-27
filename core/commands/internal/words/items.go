package words

import (
	"fmt"
	"time"

	"core/agents"
	"core/number"
	"core/storage"
	"core/tracker"
)

var _ = textCommand("open", always, `core open WHO [EFFORT] [after [N...] [[DATE] TIME]]
                                               the text of the order on stdin
                                               below a line "## Files" in it, one path on each line, up to an empty line or the
                                               next "## " heading: a new agent has these files in full from the start`, inOneAct(open))

func open(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) == 0 {
		return "", errForm
	}
	effort, after, err := assignment(words)
	if err != nil {
		return "", err
	}
	if err := needText(text); err != nil {
		return "", err
	}
	n, err := p.Tracker.Open(a, by.project, by.name, words[0], text, after, effort)
	if err != nil {
		return "", nothing("opened", err)
	}
	if after.Time.IsZero() {
		return fmt.Sprint(n), nil
	}
	return fmt.Sprintf("%d: %s%s", n, words[0], waits(" after ", after)), nil // Include the day so a wrong date is visible.
}

var _ = textCommand("pass", always, `core pass N WHO|done|dropped [EFFORT] [after [N...] [[DATE] TIME]]
                                               a text on stdin; with done and dropped there has to be one`, inOneAct(pass))

func pass(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) < 2 {
		return "", errForm
	}
	item, to := parseNumber(words[0]), words[1]
	if item == 0 {
		return "", isNo("number", words[0])
	}
	effort, after, err := assignment(words[1:])
	if err != nil {
		return "", err
	}
	if to == tracker.Done || to == tracker.Dropped { // whoever opened it has to hear what came of it
		if err := needText(text); err != nil {
			return "", err
		}
	}
	if err := p.Tracker.Pass(a, item, by.name, to, text, after, effort); err != nil {
		if i, _ := p.Tracker.Look(a, item); to == tracker.Dropped && i.State.Is != number.Open {
			n, _ := p.Queue.Withdraw(a, item) // only for its number: the act fails, and nothing of it is recorded
			if change, _ := p.Queue.Look(a, n); change.Is == number.Good {
				err = fmt.Errorf("%w"+onMain, err, n)
			}
		}
		return "", nothing("passed", err)
	}
	i, _ := p.Tracker.Look(a, item) // it may go on to a reviewer, or wait for his findings
	result := withdraw(a, p, i)
	return fmt.Sprintf("%d: %s%s%s", item, i.With, waits(" after ", i.After), by.elsewhere(i.Project)) + result, nil
}

// assignment reads WHO and what follows it in open and pass.
func assignment(words []string) (agents.Effort, tracker.After, error) {
	if words[0] == "" {
		return "", tracker.After{}, errNoName
	}
	var effort agents.Effort
	rest := words[1:]
	if words[0] == "builder" && len(rest) > 0 && agents.Effort(rest[0]).Valid() {
		effort, rest = agents.Effort(rest[0]), rest[1:]
	}
	after, err := parseAfter(rest, time.Now())
	return effort, after, err
}

const onMain = "; its change %d is on main already"

// withdraw takes back what was handed in for an item once it is dropped, and says what
// has become of it. It is empty if there is nothing, or if the item goes on.
func withdraw(a *storage.Act, p Parts, i tracker.Item) string {
	if i.With != tracker.Dropped {
		return ""
	}
	if i.Waits {
		return "; a change that was handed in for it is not taken back then"
	}
	n, there := p.Queue.Withdraw(a, i.N)
	change, _ := p.Queue.Look(a, n)
	switch {
	case !there:
		return ""
	case change.Is == number.Good:
		return fmt.Sprintf(onMain, n)
	case change.Is == number.Open:
		return fmt.Sprintf("; its change %d stays in line, because it was handed in for another item too", n)
	}
	return fmt.Sprintf(", and its change %d is taken back", n)
}

var _ = textCommand("change", always, "core change N                                  the new text on stdin", inOneAct(change))

func change(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) != 1 {
		return "", errForm
	}
	n := parseNumber(words[0])
	if n == 0 {
		return "", isNo("number", words[0])
	}
	if err := needText(text); err != nil {
		return "", err
	}
	if err := p.Tracker.Change(a, n, by.name, text); err != nil {
		return "", fmt.Errorf("Nothing was changed: %w", err)
	}
	item, _ := p.Tracker.Look(a, n)
	said := fmt.Sprintf("%d changed%s", n, by.elsewhere(item.Project))
	// Handed in: nobody hears of the new text unless the item comes back.
	if item.With == tracker.Done {
		said += waits("\nit already waits for ", item.After)
	}
	return said, nil
}
