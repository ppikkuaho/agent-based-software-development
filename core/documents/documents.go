// Package documents keeps the person's words, designs, tickets and roles, every
// version of them.
package documents

import (
	"core/documents/internal/texts"
	"core/storage"
)

// Text is one version of a document.
type Text = texts.Text

// Newer is the error of a Write whose writer has not seen the newest version. It
// carries that version.
type Newer = texts.Newer

// Door is all that the other parts know of Documents.
type Door interface {
	// Write records text as the newest version and gives the number of that
	// version. seen is the version that the writer has read, 0 if the project has
	// none of its own. If somebody else has written since, nothing is written, and
	// the error is a Newer with the newer text: the writer reads it first.
	Write(a *storage.Act, project, name, text, by string, seen int) (int, error)

	// Read gives one version of a text, or the newest if version is 0. Every
	// version stays. If the project has no text of that name, 0 gives the one that
	// comes with the program, as version 0: "role builder" and "role coordinator".
	// False: there is none.
	Read(a *storage.Act, project, name string, version int) (Text, bool)
}

// New makes the part.
func New(s *storage.Store) Door { return texts.Texts{} }
