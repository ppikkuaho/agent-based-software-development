// Package documents keeps the person's words, designs, tickets and roles, every
// version of them.
package documents

import (
	"time"

	"core/documents/internal/texts"
	"core/storage"
)

// Text is one version of a document.
type Text = texts.Text

// Newer is the error of a Write whose writer has not seen the newest version. It
// carries that version.
type Newer = texts.Newer

// Found is one line that Find has found: the name of the text, the number of the
// line and the line itself.
type Found = texts.Found

// Door is all that the other parts know of Documents.
//
// "charter" and "current work" are files in the person's own folder of the project,
// .gui2/charter.md and .gui2/current-work.md, and the file counts. If it was edited,
// Look, Read of the newest, Write and Find first record it as the next version, with the
// file's time and by "". So whoever passes on a number from here has to let the act
// be recorded, also after a Newer: otherwise the number belongs to no text, and a
// Write with it could go over a further edit that nobody has seen. While the file
// is missing or cannot be read, or the project has no folder, the newest recorded version
// counts. Without one, a missing file gives the draft that comes with the program, and
// the other two give no text.
type Door interface {
	// Write records text as the newest version and gives the number of that
	// version. seen is the version that the writer has read, 0 if that was the text
	// that comes with the program, or if there is none. If somebody else has written
	// since, nothing is written, and the error is a Newer with the newer text: the
	// writer reads it first. Let the act be recorded all the same, see above. With any
	// other error the file could not be read or written, or the project has no folder
	// for it, and nothing is recorded.
	Write(a *storage.Act, project, name, text, by string, seen int) (int, error)

	// Read gives one version of a text, or the newest if version is 0. Every
	// version stays. If the project has no text of that name, 0 gives the one that
	// comes with the program, as version 0. So it does once the project's newest is the
	// same to the letter: whoever asks for the newest then has that recorded, and the
	// program's counts, with its later changes, until somebody writes again. Only while
	// the program has the very text that the project's was written over, the project's
	// counts. For "charter" and "current work" the file goes on counting.
	//
	// With the program come "charter" and "current work", which are drafts to begin
	// with, "practice" and "practice examples", by which the manager designs with the
	// user, "new project", which says how one begins, "checks", which says what
	// project.json looks like, "every role", the paragraph that Agents gives the agents
	// of all roles, and "role builder" and the other files in internal/texts/roles,
	// without that paragraph. False: there is none.
	Read(a *storage.Act, project, name string, version int) (Text, bool)

	// Look says which version is the newest, since when and by whom, without its
	// text. by is "" if somebody has changed the file in the project's folder. False:
	// there is no text of that name.
	Look(a *storage.Act, project, name string) (version int, at time.Time, by string, ok bool)

	// Find gives the lines that have all the words, in any order, in large or small
	// letters. It looks in the newest version of every text of the project and in
	// those that come with the program, where the project's own does not count.
	Find(a *storage.Act, project, words string) []Found
}

// New makes the part. folder gives the person's own folder of a project, where the
// charter and the current work lie as files, or says why there is none now.
func New(folder func(project string) (string, error)) Door { return texts.New(folder) }
