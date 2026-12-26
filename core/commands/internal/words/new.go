package words

import (
	"fmt"
	"path/filepath"
	"strings"

	"core/commands/internal/way"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker"
)

var _ = textCommand("new", func(words []string) bool { return len(words) > 0 },
	"core new [FOLDER]                              makes FOLDER a project; on stdin what the user wants. Without FOLDER: how to begin", newProject)

// newProject is `core new [FOLDER]`.
func newProject(p Parts, r way.Request) way.Answer {
	if len(r.Words) == 1 {
		var how documents.Text
		p.Store.Act(func(a *storage.Act) error { how, _ = p.Documents.Read(a, "", "new project", 0); return nil })
		return way.Answer{Text: how.Text}
	}
	if len(r.Words) > 2 {
		return refused(r, errForm)
	}
	text := strings.TrimRight(string(r.In), "\r\n")
	if err := needText(text); err != nil {
		return refused(r, err)
	}
	folder := filepath.Clean(r.Words[1])
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(r.Dir, folder)
	}
	var n number.N
	err := p.Projects.Begin(folder, func(a *storage.Act, project string) (err error) { // whoever calls speaks for the person
		n, err = p.Tracker.Open(a, project, tracker.Person, "manager", text, tracker.After{})
		return err
	})
	if err != nil {
		return refused(r, err)
	}
	return way.Answer{Text: fmt.Sprintf("%d: manager\n", n)}
}
