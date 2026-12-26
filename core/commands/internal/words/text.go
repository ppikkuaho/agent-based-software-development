package words

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"core/commands/internal/way"
	"core/documents"
	"core/storage"
)

var _ = textCommand("write", always, "core write NAME [version N]                    the whole text on stdin; N is the version you have read", withNote(write))

func write(a *storage.Act, p Parts, by caller, words []string, text string) (way.Answer, error) {
	name, seen, err := parseText(words)
	if err != nil {
		return way.Answer{}, err
	}
	// All later work is held against this text.
	if name == "agreed" && !by.leads(a, p) {
		return way.Answer{}, errors.New("Only the manager writes agreed. Nothing was written; tell him what should change, with core tell manager.")
	}
	// The word version was forgotten, and this would become a text of its own.
	// And the text of an item, "item N", is changed only by core change, which tells who has it.
	if _, err := strconv.Atoi(name[strings.LastIndex(name, " ")+1:]); err == nil {
		return way.Answer{}, fmt.Errorf("The name %s ends with a number. Nothing was written; the version you have read is given as version N.", name)
	}
	if err := needText(text); err != nil {
		return way.Answer{}, err
	}
	_, there := p.Documents.Read(a, by.project, name, 0)
	if !there {
		if seen != unsaid {
			return way.Answer{}, fmt.Errorf("There is no text called %s here. Nothing was written; a new one is written without a version.", name)
		}
		seen = 0
	}
	version, err := p.Documents.Write(a, by.project, name, text, by.name, seen)
	var newer documents.Newer
	if !errors.As(err, &newer) {
		said := fmt.Sprintf("%s, version %d", name, version)
		if !there { // a slip in the name shows
			said += ": a new text"
		}
		return way.Answer{Text: said + "\n"}, err
	}
	// No error: the refusal may have recorded an edit in the file, and that has to stay.
	note := "Nothing was written. Read the newest first, it is on stdout: " + about(name, newer.Text)
	return way.Answer{Text: newer.Text.Text, Note: note, Exit: 1}, nil
}

func readText(a *storage.Act, p Parts, by caller, words []string, _ string) (way.Answer, error) {
	name, version, err := parseText(words)
	if err != nil {
		return way.Answer{}, err
	}
	text, ok := p.Documents.Read(a, by.project, name, max(version, 0))
	if !ok || version == 0 && text.Version != 0 { // Read gives the newest for 0
		return way.Answer{}, fmt.Errorf("There is no text called %s here.", strings.Join(words, " "))
	}
	return way.Answer{Text: text.Text, Note: about(name, text)}, nil
}

// withNote is inOneAct for a command whose stdout is a text to the last letter. Why
// it was refused goes to stderr: saved with the text, it could be written back.
func withNote(do func(a *storage.Act, p Parts, by caller, words []string, text string) (way.Answer, error)) func(Parts, way.Request) way.Answer {
	return func(p Parts, r way.Request) (answer way.Answer) {
		err := p.Store.Act(func(a *storage.Act) error {
			by, err := whoCalls(a, p, r)
			if err == nil {
				answer, err = do(a, p, by, r.Words[1:], string(r.In))
			}
			return err
		})
		if err != nil {
			return way.Answer{Note: refused(r, err).Text, Exit: 1}
		}
		return answer
	}
}

// unsaid is the version of whoever names none. No text has it, so he overwrites none.
const unsaid = -1

// parseText reads `NAME [version N]`; 0 is the version of a text as it comes with
// core. A number is no name, because `core read` would never find that text.
func parseText(words []string) (name string, version int, err error) {
	version = unsaid
	if i := slices.Index(words, "version"); i >= 0 {
		if i != len(words)-2 {
			return "", 0, errForm
		}
		if parseNumber(words[i+1]) == 0 && words[i+1] != "0" {
			return "", 0, isNo("number", words[i+1])
		}
		words, version = words[:i], int(parseNumber(words[i+1]))
	}
	name = strings.Join(words, " ") // most names have two words, such as role builder
	if name == "" || parseNumber(name) != 0 {
		return "", 0, errForm
	}
	return name, version, nil
}

// about is the line on stderr that goes with a text.
func about(name string, text documents.Text) string {
	if text.Version == 0 {
		return name + ", version 0, as it comes with core\n"
	}
	by := text.By
	if by == "" {
		by = "somebody in the file"
	}
	return fmt.Sprintf("%s, version %d by %s, %s\n", name, text.Version, by, when(text.At))
}
