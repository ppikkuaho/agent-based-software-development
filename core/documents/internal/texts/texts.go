// Package texts knows where a text lies, its versions, and which texts come with
// the program.
package texts

import (
	"embed"
	"fmt"
	"strings"
	"time"

	"core/storage"
)

// Text is one version of a document.
type Text struct {
	Text, By string
	Version  int
	At       time.Time
}

// Newer is the error of a Write whose writer has not seen the newest version. It
// carries that version.
type Newer struct{ Text Text }

func (n Newer) Error() string {
	return fmt.Sprintf("nothing was written: the newest version is %d, by %s; read it first", n.Text.Version, n.Text.By)
}

// Found is one line that Find has found, in the text Name.
type Found struct {
	Name string
	Line int
	Text string
}

// A version is never replaced, only the number of the newest one is.
var (
	versions = storage.Of[Text]("documents", "version")
	newest   = storage.Of[int]("documents", "newest")
)

// roles has the texts that come with the program: "role builder" is roles/builder.md.
//
//go:embed roles
var roles embed.FS

// Texts is the door of Documents; what it does is described there.
type Texts struct{}

func (t Texts) Write(a *storage.Act, project, name, text, by string, seen int) (int, error) {
	last, _ := newest.Get(a, key(project, name))
	if seen != last {
		now, _ := t.Read(a, project, name, 0)
		return 0, Newer{now}
	}
	next := last + 1
	versions.Put(a, versionKey(project, name, next), Text{Text: text, By: by, Version: next, At: time.Now()})
	newest.Put(a, key(project, name), next)
	return next, nil
}

func (Texts) Read(a *storage.Act, project, name string, version int) (Text, bool) {
	if version == 0 {
		last, written := newest.Get(a, key(project, name))
		if !written {
			return shipped(name)
		}
		version = last
	}
	return versions.Get(a, versionKey(project, name, version))
}

func (Texts) Look(a *storage.Act, project, name string) (version int, at time.Time, by string, ok bool) {
	panic("not built yet: documents.Look")
}

func (Texts) Find(a *storage.Act, project, words string) []Found {
	panic("not built yet: documents.Find")
}

// shipped gives the text of that name that comes with the program, as version 0.
func shipped(name string) (Text, bool) {
	role, is := strings.CutPrefix(name, "role ")
	if !is {
		return Text{}, false
	}
	text, err := roles.ReadFile("roles/" + role + ".md")
	if err != nil {
		return Text{}, false // no role of that name comes with the program
	}
	return Text{Text: string(text)}, true
}

// key quotes both, so that no two pairs of project and name have the same one.
func key(project, name string) string { return fmt.Sprintf("%q %q", project, name) }

func versionKey(project, name string, version int) string {
	return fmt.Sprintf("%s %d", key(project, name), version)
}
