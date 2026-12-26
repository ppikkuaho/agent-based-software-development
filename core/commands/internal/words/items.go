package words

import (
	"fmt"
	"time"

	"core/number"
	"core/storage"
	"core/tracker"
)

var _ = textCommand("open", always, `core open WHO [after [N...] [[DATE] TIME]]     the text of the order on stdin
                                               below a line "## Files" in it, one path on each line, up to an empty line or the
                                               next "## " heading: a new agent has these files in full from the start`, inOneAct(open))

func open(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) == 0 {
		return "", errForm
	}
	after, err := parseAfter(words[1:], time.Now())
	if err != nil {
		return "", err
	}
	if err := needText(text); err != nil {
		return "", err
	}
	if err := exists(a, p, by.project, words[0]); err != nil {
		return "", err
	}
	n, err := p.Tracker.Open(a, by.project, by.name, words[0], text, after)
	if err != nil {
		return "", fmt.Errorf("Nothing was opened: %w", err)
	}
	if after.Time.IsZero() {
		return fmt.Sprint(n), nil
	}
	return fmt.Sprintf("%d: %s%s", n, words[0], waits(" after ", after)), nil // the day shows a slip
}

var _ = textCommand("pass", always, `core pass N WHO|done|dropped [after [N...] [[DATE] TIME]]
                                               a text on stdin, if there is something to say`, inOneAct(pass))

func pass(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) < 2 {
		return "", errForm
	}
	item, to := parseNumber(words[0]), words[1]
	after, err := parseAfter(words[2:], time.Now())
	if item == 0 {
		return "", isNo("number", words[0])
	}
	if err != nil {
		return "", err
	}
	if to == tracker.Dropped { // whoever opened it has to hear why
		err = needText(text)
	} else if to != tracker.Done {
		err = exists(a, p, by.project, to)
	}
	if err != nil {
		return "", err
	}
	if err := p.Tracker.Pass(a, item, by.name, to, text, after); err != nil {
		return "", fmt.Errorf("Nothing was passed: %w", err)
	}
	i, _ := p.Tracker.Look(a, item) // it may go on to a reviewer, or wait for his findings
	return fmt.Sprintf("%d: %s%s%s", item, i.With, waits(" after ", i.After), by.elsewhere(i.Project)) + withdrawn(a, p, i), nil
}

// withdrawn takes back what was handed in for an item once it is dropped, and says what
// has become of it. It is empty if there is nothing, or if the item goes on.
func withdrawn(a *storage.Act, p Parts, i tracker.Item) string {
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
		return fmt.Sprintf("; its change %d is on main already", n)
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

// exists refuses a slip of the pen at once. An item may start much later, and
// would then be given to nobody.
func exists(a *storage.Act, p Parts, project, who string) error {
	if who == tracker.Person {
		return nil
	}
	if _, ok := p.Agents.Look(a, who); ok {
		return nil
	}
	if _, ok := p.Documents.Read(a, project, "role "+who, 0); ok {
		return nil
	}
	return nobody(who)
}
