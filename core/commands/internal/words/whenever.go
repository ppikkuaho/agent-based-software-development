package words

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"core/storage"
	"core/tracker"
)

var _ = textCommand("whenever", func(words []string) bool { return len(words) > 0 && !drops(words) }, `core whenever                                  what runs by itself in the project
core whenever NAME N changes [in FOLDER] [latest 24h] to WHO
                                               the text on stdin; "core/*" is each folder in core; quote it, and a NAME of several words
core whenever "main is red" to WHO             the text on stdin
core whenever drop NAME`, inOneAct(whenever))

// drops says if words are `drop NAME`.
func drops(words []string) bool { return len(words) == 2 && words[0] == "drop" }

func whenever(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) == 0 {
		return allAutomations(p.Tracker.Automations(a, by.project)), nil
	}
	if drops(words) {
		if !slices.ContainsFunc(p.Tracker.Automations(a, by.project), func(w tracker.Automation) bool { return w.Name == words[1] }) {
			return "", fmt.Errorf("No automation here is called %s. Nothing was done.", words[1])
		}
		return words[1] + ": dropped", p.Tracker.Whenever(a, tracker.Automation{Project: by.project, Name: words[1]})
	}
	w, err := parseAutomation(words)
	if err != nil {
		return "", err
	}
	if w.To == "" {
		return "", errNoName
	}
	if err := needText(text); err != nil {
		return "", err
	}
	w.Project, w.Text = by.project, text
	return holds(w), p.Tracker.Whenever(a, w)
}

// allAutomations has an empty line between two.
func allAutomations(list []tracker.Automation) string {
	if len(list) == 0 {
		return "Nothing runs by itself."
	}
	var all []string
	for _, w := range list {
		all = append(all, strings.TrimRight(holds(w), "\n"))
	}
	return strings.Join(all, "\n\n")
}

// parseAutomation reads `NAME N changes [in FOLDER] [latest 24h] to WHO`, or
// `"main is red" to WHO`.
func parseAutomation(words []string) (w tracker.Automation, err error) {
	if words[0] == tracker.MainIsRed { // counting changes, it would look at main no more
		if len(words) != 3 || words[1] != "to" {
			return w, fmt.Errorf(`"%[1]s" looks at main and counts no changes: core whenever "%[1]s" to WHO. Nothing was done.`, words[0])
		}
		return tracker.Automation{Name: words[0], When: tracker.When{Red: true}, To: words[2]}, nil
	}
	if len(words) < 5 || words[2] != "changes" {
		return w, errForm
	}
	if parseNumber(words[1]) == 0 {
		return w, isNo("number", words[1])
	}
	w.Name, w.When.Changes = words[0], int(parseNumber(words[1]))
	words = words[3:]
	if len(words) > 2 && words[0] == "in" {
		w.When.In = path.Clean(words[1]) // the shell completes core to core/
		if w.When.In == "." {
			w.When.In = "" // everything
		}
		words = words[2:]
	}
	if len(words) > 2 && words[0] == "latest" {
		if w.When.Latest, err = time.ParseDuration(words[1]); err != nil || w.When.Latest <= 0 {
			return w, isNo(length, words[1])
		}
		words = words[2:]
	}
	if len(words) != 2 || words[0] != "to" {
		return w, errForm
	}
	w.To = words[1]
	return w, nil
}

// holds says what an automation does, with its text. The word before the text keeps it from
// being read as news.
func holds(w tracker.Automation) string {
	said := fmt.Sprintf("%s: after %d changes", w.Name, w.When.Changes)
	if w.When.Red {
		said = w.Name + ": each time main is red"
	}
	if w.When.In != "" {
		said += " in " + w.When.In
	}
	if w.When.Latest != 0 {
		// 24h, not 24h0m0s
		said += ", at the latest after " + strings.NewReplacer("h0m0s", "h", "m0s", "m").Replace(w.When.Latest.String())
	}
	return said + ", to " + w.To + ". Sent only then:" + below(w.Text)
}
