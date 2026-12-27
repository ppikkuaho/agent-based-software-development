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
	"core new [FOLDER [own]]                        makes FOLDER a project; on stdin what the user wants. Without FOLDER: how to begin\n"+
		"                                               own: it is no project that has moved there, which core new asks if it can be one", newProject)

// newProject is `core new [FOLDER [own]]`.
func newProject(p Parts, r way.Request) way.Answer {
	if len(r.Words) == 1 {
		var how documents.Text
		p.Store.Act(func(a *storage.Act) error { how, _ = p.Documents.Read(a, "", "new project", 0); return nil })
		return way.Answer{Text: how.Text}
	}
	own := len(r.Words) == 3 && r.Words[2] == "own"
	if len(r.Words) > 2 && !own {
		return refused(r, errForm)
	}
	text := strings.TrimRight(string(r.In), "\r\n")
	if err := needText(text); err != nil {
		return refused(r, err)
	}
	folder := absolute(r, r.Words[1])
	var n number.N
	akin, err := p.Projects.Begin(folder, own, func(a *storage.Act, project string) (err error) { // whoever calls speaks for the person
		n, err = p.Tracker.Open(a, project, tracker.Person, "manager", text, tracker.After{}, "")
		return err
	})
	if err != nil {
		return refused(r, err)
	}
	said := fmt.Sprintf("%d: manager\n", n)
	for _, other := range akin {
		said += fmt.Sprintf("%s has the same history as the project %s, in %s, and is a project of its own.\n", folder, other.Name, other.Folder)
	}
	return way.Answer{Text: said}
}

// absolute is the folder that whoever calls means with path.
func absolute(r way.Request, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(r.Dir, path)
}
