package words

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/tracker"
)

func itemInFull(i tracker.Item) string {
	opened := ""
	if i.Opener != i.From {
		opened = ", opened by " + i.Opener
	}
	return fmt.Sprintf("%d %s, %s, from %s%s%s\n\n%s", i.N, is(i.State), stands(i), i.From,
		waits(" after ", tracker.After{Numbers: i.Waited}), opened, i.Text)
}

func changeInFull(n number.N, c mergequeue.Report) string {
	said := fmt.Sprintf("%d %s", n, is(c.State))
	if c.Main != "" {
		said += ", on main as " + c.Main
	}
	if len(c.Files) > 0 {
		said += "\n\nTouched:\n" + strings.Join(c.Files, "\n")
	}
	return said + below(c.Why)
}

func runInFull(n number.N, r machines.Report) string {
	said := fmt.Sprintf("%d %s%s", n, is(r.State), because(r.State))
	if r.Where != "" { // it has begun
		said += ", on " + r.Where
		if r.Is == number.Open {
			said += ", since " + when(r.Since)
		} else {
			said += fmt.Sprintf(", exit %d, %s%s", r.Exit, r.Used.Took.Round(time.Second), cost(r.Used))
		}
	}
	if r.Starts > 1 {
		said += fmt.Sprintf(", begun %d times", r.Starts)
	}
	return said + below(r.Output)
}

func nobody(who string) error { return fmt.Errorf("Nobody is called %s here. Nothing was done.", who) }

func needText(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("The text on stdin is empty. Nothing was done.")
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

func because(s number.State) string {
	if s.Why == "" {
		return ""
	}
	return " (" + s.Why + ")"
}

// cost is empty for a run that was broken off, of which only the time is known.
func cost(u machines.Used) string {
	if u.Memory == 0 {
		return ""
	}
	return fmt.Sprintf(", processor %.1f s, memory %.0f MB in its largest process", u.Processor.Seconds(), float64(u.Memory)/1e6)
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
