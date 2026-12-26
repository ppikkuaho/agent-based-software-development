package words

import (
	"fmt"
	"path"
	"strings"
	"time"

	"core/storage"
	"core/tracker"
)

var _ = textCommand("whenever", func(words []string) bool { return !drops(words) }, `core whenever NAME N changes [in FOLDER] [latest 24h] to WHO
                                               the text on stdin; "core/*" is each folder in core; quote it, and a NAME of several words
core whenever drop NAME`, inOneAct(whenever))

// drops says if words are `drop NAME`.
func drops(words []string) bool { return len(words) == 2 && words[0] == "drop" }

func whenever(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if drops(words) {
		p.Tracker.Whenever(a, tracker.Automation{Project: by.project, Name: words[1]})
		return words[1] + ": dropped", nil
	}
	w, err := parseAutomation(words)
	if err != nil {
		return "", err
	}
	if err := needText(text); err != nil {
		return "", err
	}
	if err := exists(a, p, by.project, w.To); err != nil {
		return "", err
	}
	w.Project, w.Text = by.project, text
	p.Tracker.Whenever(a, w)
	return holds(w), nil
}

// parseAutomation reads `NAME N changes [in FOLDER] [latest 24h] to WHO`.
func parseAutomation(words []string) (w tracker.Automation, err error) {
	if len(words) < 5 || parseNumber(words[1]) == 0 || words[2] != "changes" {
		return w, errForm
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
			return w, errForm
		}
		words = words[2:]
	}
	if len(words) != 2 || words[0] != "to" {
		return w, errForm
	}
	w.To = words[1]
	return w, nil
}

// holds says what an automation of changes does, with its text.
func holds(w tracker.Automation) string {
	said := fmt.Sprintf("%s: after %d changes", w.Name, w.When.Changes)
	if w.When.In != "" {
		said += " in " + w.When.In
	}
	if w.When.Latest != 0 {
		// 24h, not 24h0m0s
		said += ", at the latest after " + strings.NewReplacer("h0m0s", "h", "m0s", "m").Replace(w.When.Latest.String())
	}
	return said + ", to " + w.To + below(w.Text)
}
