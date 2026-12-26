// Package texts knows where a text lies, its versions, and which texts come with
// the program.
package texts

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"log"
	"maps"
	"slices"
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
	by := n.Text.By
	if by == "" {
		by = "somebody in the file"
	}
	return fmt.Sprintf("nothing was written: the newest version is %d, by %s; read it first", n.Text.Version, by)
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
	newest   = storage.Of[latest]("documents", "newest")
)

// latest is the number of the newest version of a text, with the names that its
// key was made of.
type latest struct {
	Project, Name string
	Version       int
	Shipped       bool   // it was the same as the text that came with the program
	Over          string // the mark of the program's text when it was written; "": from a version that kept none
}

// files has the texts that come with the program: "role builder" is
// roles/builder.md, and others names the rest.
//
//go:embed roles drafts
var files embed.FS

// others has the texts that a new project begins with, all of steering among them,
// the one that says how it begins, the one that says what project.json looks like, and
// the paragraph for the agents of every role.
var others = map[string]string{
	"charter":           "drafts/charter.md",
	"current work":      "drafts/current-work.md",
	"practice":          "drafts/practice.md",
	"practice examples": "drafts/practice-examples.md",
	"new project":       "drafts/new-project.md",
	"checks":            "drafts/checks.md",
	"every role":        "drafts/every-role.md",
}

// Texts is the door of Documents; what it does is described there.
type Texts struct {
	folder func(project string) (string, error)
	logged map[string]bool // the failures that the log has; used only inside an act
}

func New(folder func(project string) (string, error)) Texts { return Texts{folder, map[string]bool{}} }

func (t Texts) Write(a *storage.Act, project, name, text, by string, seen int) (int, error) {
	now, _, err := t.takeUp(a, project, name)
	if err != nil {
		return 0, fmt.Errorf("nothing was written: %w", err)
	}
	if seen != now.Version {
		return 0, Newer{now}
	}
	// The file comes first. If the program ends before the record, the next look
	// takes the new text up; the other way round the old one would come back as an edit.
	file, err := t.file(project, name)
	if err == nil && file != "" {
		err = writeFile(file, text)
	}
	if err != nil {
		return 0, fmt.Errorf("nothing was written: %w", err)
	}
	return record(a, project, name, Text{Text: text, By: by, At: time.Now()}).Version, nil
}

func (t Texts) Read(a *storage.Act, project, name string, version int) (Text, bool) {
	if version != 0 {
		return versions.Get(a, versionKey(project, name, version))
	}
	now, ok, err := t.takeUp(a, project, name)
	if err != nil && !t.logged[err.Error()] {
		t.logged[err.Error()] = true
		log.Printf("the newest recorded version of %q counts, not the file: %v", name, err)
	}
	return now, ok
}

func (t Texts) Look(a *storage.Act, project, name string) (version int, at time.Time, by string, ok bool) {
	now, ok := t.Read(a, project, name, 0)
	return now.Version, now.At, now.By, ok
}

// takeUp gives the newest version. If the file has another text, that is recorded
// first as the next one. With an error, the file could not be read or the project has no
// folder now, and the version is the newest recorded one. If there is none, there is no
// text: a draft would be taken for what stands in the file.
func (t Texts) takeUp(a *storage.Act, project, name string) (Text, bool, error) {
	now, ok := recorded(a, project, name)
	file, err := t.file(project, name)
	if err == nil && file == "" {
		return now, ok, nil
	}
	var text string
	var at time.Time
	var there bool
	if err == nil {
		text, at, there, err = readFile(file)
	}
	if err != nil && now.Version == 0 {
		return Text{}, false, err
	}
	if !there || ok && text == now.Text {
		return now, ok, err
	}
	return record(a, project, name, Text{Text: text, At: at}), true, nil
}

// recorded gives the newest version in the records, or else the text that comes
// with the program. Once the two are the same, the program's counts until the next
// write: otherwise the project's own would hide every later change of it. But not the
// text that the project's own was written over: that is no later one, somebody has gone
// back to an older version of the program.
func recorded(a *storage.Act, project, name string) (Text, bool) {
	last, written := newest.Get(a, key(project, name))
	program, ships := shipped(name)
	if !written || last.Shipped && ships && mark(program.Text) != last.Over {
		return program, ships
	}
	own, ok := versions.Get(a, versionKey(project, name, last.Version))
	if _, isFile := steering[name]; isFile || !ships || own.Text != program.Text {
		return own, ok
	}
	if !last.Shipped { // or every look would write
		last.Shipped = true
		newest.Put(a, key(project, name), last)
	}
	return program, true
}

// record gives text the number after the last recorded one, which is not always the one
// that counts: that can be version 0, with versions of the project's own before it.
func record(a *storage.Act, project, name string, text Text) Text {
	last, _ := newest.Get(a, key(project, name))
	text.Version = last.Version + 1
	versions.Put(a, versionKey(project, name, text.Version), text)
	program, _ := shipped(name)
	newest.Put(a, key(project, name), latest{Project: project, Name: name, Version: text.Version, Over: mark(program.Text)})
	return text
}

// mark tells one text of the program from another.
func mark(text string) string { return fmt.Sprintf("%.8x", sha256.Sum256([]byte(text))) }

func (t Texts) Find(a *storage.Act, project, words string) []Found {
	wanted := strings.Fields(strings.ToLower(words))
	var found []Found
	for _, name := range names(a, project) {
		text, _ := t.Read(a, project, name, 0)
		for i, line := range strings.Split(text.Text, "\n") {
			low := strings.ToLower(line)
			lacks := func(word string) bool { return !strings.Contains(low, word) }
			if !slices.ContainsFunc(wanted, lacks) {
				found = append(found, Found{Name: name, Line: i + 1, Text: line})
			}
		}
	}
	return found
}

// names gives the name of every text that the project can have, each once: the
// recorded ones and those that come with the program. All that can be files are
// among these.
func names(a *storage.Act, project string) []string {
	all := slices.Collect(maps.Keys(others))
	for _, last := range newest.All(a) {
		if last.Project == project {
			all = append(all, last.Name)
		}
	}
	roles, err := files.ReadDir("roles")
	if err != nil {
		panic(err) // the folder is part of the program
	}
	for _, file := range roles {
		all = append(all, "role "+strings.TrimSuffix(file.Name(), ".md"))
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// shipped gives the text of that name that comes with the program, as version 0.
func shipped(name string) (Text, bool) {
	role, is := strings.CutPrefix(name, "role ")
	path, ok := others[name]
	if is && !ok {
		path = "roles/" + role + ".md"
	}
	raw, err := files.ReadFile(path)
	if err != nil {
		return Text{}, false // no text of that name comes with the program
	}
	return Text{Text: string(raw)}, true
}

// key quotes both, so that no two pairs of project and name have the same one.
func key(project, name string) string { return fmt.Sprintf("%q %q", project, name) }

func versionKey(project, name string, version int) string {
	return fmt.Sprintf("%s %d", key(project, name), version)
}
