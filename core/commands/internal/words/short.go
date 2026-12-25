package words

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"core/commands/internal/way"
	"core/number"
	"core/storage"
	"core/tracker"
)

var _ = command("open", `core open WHO [after [N...] [[DATE] TIME]]     the text of the order on stdin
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
	if err := needNoneBad(a, p, after); err != nil {
		return "", fmt.Errorf("Nothing was opened: %w", err)
	}
	n := p.Tracker.Open(a, by.project, by.name, words[0], text, after)
	if after.Time.IsZero() {
		return fmt.Sprint(n), nil
	}
	return fmt.Sprintf("%d: %s%s", n, words[0], waits(" after ", after)), nil // the day shows a slip
}

var _ = command("pass", `core pass N WHO|done|dropped [after [N...] [[DATE] TIME]]
                                               a text on stdin, if there is something to say`, inOneAct(pass))

func pass(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) < 2 {
		return "", errForm
	}
	item, to := parseNumber(words[0]), words[1]
	after, err := parseAfter(words[2:], time.Now())
	if item == 0 {
		return "", errForm
	}
	if err != nil {
		return "", err
	}
	if to == "dropped" { // whoever opened it has to hear why
		err = needText(text)
	} else if to != "done" {
		err = exists(a, p, by.project, to)
	}
	if err != nil {
		return "", err
	}
	if err := needNoneBad(a, p, after); err != nil {
		return "", fmt.Errorf("Nothing was passed: %w", err)
	}
	if err := p.Tracker.Pass(a, item, by.name, to, text, after); err != nil {
		return "", fmt.Errorf("Nothing was passed: %w", err)
	}
	return fmt.Sprintf("%d: %s%s", item, to, waits(" after ", after)), nil
}

var _ = command("change", "core change N                                  the new text on stdin", inOneAct(change))

func change(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) != 1 || parseNumber(words[0]) == 0 {
		return "", errForm
	}
	if err := needText(text); err != nil {
		return "", err
	}
	n := parseNumber(words[0])
	if err := p.Tracker.Change(a, n, by.name, text); err != nil {
		return "", fmt.Errorf("Nothing was changed: %w", err)
	}
	said := fmt.Sprintf("%d changed", n)
	// Handed in: nobody hears of the new text unless the item comes back.
	if item, _ := p.Tracker.Look(a, n); item.With == "done" {
		said += waits("\nit already waits for ", item.After)
	}
	return said, nil
}

var _ = command("tell", "core tell AGENT|ROLE                           the message on stdin", inOneAct(tell))

func tell(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) != 1 {
		return "", errForm
	}
	if err := needText(text); err != nil {
		return "", err
	}
	message := fmt.Sprintf("[Agent message from %s]\n%s[End of message]", by.name, line(text))
	agent := p.Agents.Tell(a, by.project, words[0], message)
	if agent == "" {
		return "", nobody(words[0])
	}
	if _, ok := p.Agents.Look(a, by.name); ok { // it may stop until the answer is there; 99 of 100 come in this time
		p.Tracker.Wake(a, by.name, "", tracker.After{Time: time.Now().Add(15 * time.Minute)})
	}
	return agent, nil
}

var _ = command("list", "core list", inOneAct(list))

func list(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	if len(words) != 0 {
		return "", errForm
	}
	var lines []string
	for _, i := range p.Tracker.List(a, by.project) {
		lines = append(lines, inOneLine(i))
	}
	if lines == nil {
		return "Nothing is open.", nil
	}
	return strings.Join(lines, "\n"), nil
}

var _ = command("read", "core read N|NAME [version N]", read)

func read(p Parts, r way.Request) way.Answer {
	if len(r.Words) == 2 && parseNumber(r.Words[1]) != 0 {
		return inOneAct(readNumber)(p, r)
	}
	return withNote(readText)(p, r)
}

func readNumber(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	n := parseNumber(words[0])
	if i, ok := p.Tracker.Look(a, n); ok {
		return fmt.Sprintf("%d %s, %s, from %s%s\n\n%s", n, is(i.State), stands(i), i.From,
			waits(" after ", tracker.After{Numbers: i.Waited}), i.Text), nil
	}
	if c, ok := p.Queue.Look(a, n); ok {
		said := fmt.Sprintf("%d %s", n, is(c.State))
		if c.Main != "" {
			said += ", on main as " + c.Main
		}
		if c.Is == number.Good && len(c.Files) > 0 { // Those in conflict are in Why.
			said += "\n\nTouched:\n" + strings.Join(c.Files, "\n")
		}
		return said + below(c.Why), nil
	}
	if r, ok := p.Machines.Look(a, n); ok {
		said := fmt.Sprintf("%d %s%s", n, is(r.State), because(r.State))
		if r.Where != "" { // it has begun
			said += ", on " + r.Where
			if r.Is == number.Open {
				said += ", since " + when(r.Since)
			} else {
				said += fmt.Sprintf(", exit %d, %s", r.Exit, r.Used.Took.Round(time.Second))
			}
		}
		return said + below(r.Output), nil
	}
	return "", fmt.Errorf("There is no %d.", n)
}

// exists refuses a slip of the pen at once. An item may start much later, and
// would then be given to nobody.
func exists(a *storage.Act, p Parts, project, who string) error {
	if who == "person" {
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

func nobody(who string) error { return fmt.Errorf("Nobody is called %s here. Nothing was done.", who) }

func needText(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("The text on stdin is empty. Nothing was done.")
	}
	return nil
}

// needNoneBad refuses to wait for what can never be good: the item would come
// straight back to the caller, who would take it for passed on.
func needNoneBad(a *storage.Act, p Parts, after tracker.After) error {
	for _, n := range after.Numbers {
		var state number.State
		if i, ok := p.Tracker.Look(a, n); ok {
			state = i.State
		} else if c, ok := p.Queue.Look(a, n); ok {
			state = c.State
		} else if r, ok := p.Machines.Look(a, n); ok {
			state = r.State
		} else {
			return fmt.Errorf("there is no %d", n)
		}
		if state.Is == number.Bad {
			return fmt.Errorf("%d is bad%s", n, because(state))
		}
	}
	return nil
}

// parseNumber gives 0 if word is no number of an item, a run or a change.
func parseNumber(word string) number.N {
	n, err := strconv.ParseInt(word, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return number.N(n)
}

// parseAfter reads `after [N...] [[DATE] TIME]`, or nothing.
func parseAfter(words []string, now time.Time) (after tracker.After, err error) {
	if len(words) == 0 {
		return after, nil
	}
	if words[0] != "after" || len(words) == 1 {
		return after, errForm
	}
	for i, word := range words[1:] {
		n := parseNumber(word)
		if n == 0 {
			after.Time, err = parseTime(words[1+i:], now)
			return after, err
		}
		after.Numbers = append(after.Numbers, n)
	}
	return after, nil
}

// inOneLine is an item in a list. The reason can be the whole output of a check;
// core read shows all of it.
func inOneLine(i tracker.Item) string {
	i.State.Why = firstLine(i.State.Why)
	return fmt.Sprintf("%d %s: %s", i.N, stands(i), firstLine(i.Text))
}

func firstLine(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return first
}

// stands says with whom an item is, since when, what it waits for, and what its
// agent waits to be woken for. That comes last: the reason belongs to the item.
func stands(i tracker.Item) string {
	return fmt.Sprintf("with %s since %s%s%s%s", i.With, when(i.Since), waits(", after ", i.After), because(i.State),
		waits(", to be woken after ", tracker.After{Numbers: i.Wake, Time: i.WakeAt}))
}

// waits is empty if after is.
func waits(lead string, after tracker.After) string {
	var parts []string
	if len(after.Numbers) > 0 {
		parts = append(parts, strings.Trim(fmt.Sprint(after.Numbers), "[]"))
	}
	if !after.Time.IsZero() {
		parts = append(parts, when(after.Time))
	}
	if parts == nil {
		return ""
	}
	return lead + strings.Join(parts, ", ")
}

func because(s number.State) string {
	if s.Why == "" {
		return ""
	}
	return " (" + s.Why + ")"
}

func below(output string) string {
	if output == "" {
		return ""
	}
	return "\n\n" + output
}

func is(s number.State) string { return [...]string{"open", "good", "bad"}[s.Is] }

// when shows the year only if it is not this one: there it can be a slip.
func when(t time.Time) string {
	if t.Local().Year() != time.Now().Year() {
		return t.Local().Format("2 Jan 2006 15:04")
	}
	return t.Local().Format("2 Jan 15:04")
}
