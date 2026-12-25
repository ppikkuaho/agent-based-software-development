// Package documents keeps the person's words, designs, tickets and roles, every
// version of them.
package documents

import (
	"time"

	"core/storage"
)

// Text is one version of a document.
type Text struct {
	Text, By string
	Version  int
	At       time.Time
}

// Door is all that the other parts know of Documents.
type Door interface {
	// Write records text as the newest version and gives the number of that
	// version. seen is the version that the writer has read. If somebody else has
	// written since, nothing is written, and the error says so: the writer reads
	// the newer text first.
	Write(a *storage.Act, project, name, text, by string, seen int) (int, error)

	// Read gives one version of a text, or the newest if version is 0. Every
	// version stays. False: there is none.
	Read(a *storage.Act, project, name string, version int) (Text, bool)
}

type door struct{}

// New makes the part.
func New(s *storage.Store) Door { return door{} }

func (door) Write(a *storage.Act, project, name, text, by string, seen int) (int, error) {
	panic("not built yet: documents.Write")
}

func (door) Read(a *storage.Act, project, name string, version int) (Text, bool) {
	panic("not built yet: documents.Read")
}
