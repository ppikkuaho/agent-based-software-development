package words

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"core/commands/internal/way"
	"core/documents"
	"core/storage"
)

var _ = command("write", "core write NAME [version N]                    the whole text on stdin; N is the version you have read", withNote(write))

func write(a *storage.Act, p Parts, by caller, words []string, text string) (way.Answer, error) {
	name, seen, err := parseText(words)
	if err != nil {
		return way.Answer{}, err
	}
	if err := needText(text); err != nil {
		return way.Answer{}, err
	}
	if !utf8.ValidString(text) {
		return way.Answer{}, errors.New("The text on stdin is not UTF-8, so letters of it would be lost. Nothing was done.")
	}
	version, err := p.Documents.Write(a, by.project, name, text, by.name, seen)
	var newer documents.Newer
	if !errors.As(err, &newer) {
		return way.Answer{Text: fmt.Sprintf("%s, version %d\n", name, version)}, err
	}
	if newer.Text == (documents.Text{}) {
		return way.Answer{}, fmt.Errorf("There is no text called %s here. Nothing was written; a new one is written without a version.", name)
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
	text, ok := p.Documents.Read(a, by.project, name, version)
	if !ok {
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
			return way.Answer{Note: line(err.Error()), Exit: 1}
		}
		return answer
	}
}

// parseText reads `NAME [version N]`; without a version it gives 0. A number is no
// name, because `core read` would never find that text.
func parseText(words []string) (name string, version int, err error) {
	if i := slices.Index(words, "version"); i >= 0 {
		if i != len(words)-2 || parseNumber(words[i+1]) == 0 {
			return "", 0, errForm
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
		return name + ", as it comes with core\n"
	}
	by := text.By
	if by == "" {
		by = "somebody in the file"
	}
	return fmt.Sprintf("%s, version %d by %s, %s\n", name, text.Version, by, when(text.At))
}
