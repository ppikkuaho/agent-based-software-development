package words

import (
	"errors"
	"fmt"
	"strings"

	"core/storage"
)

var _ = command("find", "core find WORDS                                the lines that have all of them, in every text of the project", inOneAct(find))

// find answers as grep does, also with exit 1 if no line has the words.
func find(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	wanted := strings.Join(words, " ")
	if strings.TrimSpace(wanted) == "" {
		return "", errForm
	}
	var lines []string
	for _, f := range p.Documents.Find(a, by.project, wanted) {
		lines = append(lines, fmt.Sprintf("%s:%d: %s", f.Name, f.Line, f.Text))
	}
	if lines == nil {
		return "", errors.New("No line has all these words.")
	}
	return strings.Join(lines, "\n"), nil
}
