// Package texts knows where a text lies, its versions, and which texts come with
// the program.
package texts

import (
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
}

// files has the texts that come with the program: "role builder" is
// roles/builder.md, and others names the rest.
//
//go:embed roles drafts
var files embed.FS

// everyRole is the paragraph that ends every role's text that comes with the program,
// before the names of its files.
//
//go:embed every-role.md
var everyRole string

// others has the texts that a new project begins with, all of steering among them,
// the one that says how it begins, and the one that says what project.json looks like.
var others = map[string]string{
	"charter":           "drafts/charter.md",
	"current work":      "drafts/current-work.md",
	"practice":          "drafts/practice.md",
	"practice examples": "drafts/practice-examples.md",
	"new project":       "drafts/new-project.md",
	"checks":            "drafts/checks.md",
}

// Texts is the door of Documents; what it does is described there.
type Texts struct {
	folder func(project string) string
	logged map[string]bool // the files whose failure the log has; used only inside an act
}

func New(folder func(project string) string) Texts { return Texts{folder, map[string]bool{}} }

func (t Texts) Write(a *storage.Act, project, name, text, by string, seen int) (int, error) {
	file := t.file(project, name)
	now, _, err := takeUp(a, project, name, file)
	if err != nil {
		return 0, fmt.Errorf("nothing was written: %w", err)
	}
	if seen != now.Version {
		return 0, Newer{now}
	}
	// The file comes first. If the program ends before the record, the next look
	// takes the new text up; the other way round the old one would come back as an edit.
	if file != "" {
		if err := writeFile(file, text); err != nil {
			return 0, fmt.Errorf("nothing was written: %w", err)
		}
	}
	return record(a, project, name, Text{Text: text, By: by, Version: seen + 1, At: time.Now()}).Version, nil
}

func (t Texts) Read(a *storage.Act, project, name string, version int) (Text, bool) {
	if version != 0 {
		return versions.Get(a, versionKey(project, name, version))
	}
	file := t.file(project, name)
	now, ok, err := takeUp(a, project, name, file)
	if err != nil && !t.logged[file] {
		t.logged[file] = true
		log.Printf("the newest recorded version of %q counts, not the file: %v", name, err)
	}
	return now, ok
}

func (t Texts) Look(a *storage.Act, project, name string) (version int, at time.Time, by string, ok bool) {
	now, ok := t.Read(a, project, name, 0)
	return now.Version, now.At, now.By, ok
}

// takeUp gives the newest version. If the file has another text, that is recorded
// first as the next one. With an error, the file could not be read, and the
// version is the newest recorded one. If there is none, there is no text: a draft
// would be taken for what stands in the file.
func takeUp(a *storage.Act, project, name, file string) (Text, bool, error) {
	now, ok := recorded(a, project, name)
	if file == "" {
		return now, ok, nil
	}
	text, at, there, err := readFile(file)
	if err != nil && now.Version == 0 {
		return Text{}, false, err
	}
	if !there || ok && text == now.Text {
		return now, ok, err
	}
	return record(a, project, name, Text{Text: text, Version: now.Version + 1, At: at}), true, nil
}

// recorded gives the newest version in the records, or else the text that comes
// with the program.
func recorded(a *storage.Act, project, name string) (Text, bool) {
	last, written := newest.Get(a, key(project, name))
	if !written {
		return shipped(name)
	}
	return versions.Get(a, versionKey(project, name, last.Version))
}

func record(a *storage.Act, project, name string, text Text) Text {
	versions.Put(a, versionKey(project, name, text.Version), text)
	newest.Put(a, key(project, name), latest{project, name, text.Version})
	return text
}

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
	text := string(raw)
	if is {
		end := strings.Index(text+"\n## Files\n", "\n## Files\n")
		text = text[:end] + "\n" + everyRole + text[end:]
	}
	return Text{Text: text}, true
}

// key quotes both, so that no two pairs of project and name have the same one.
func key(project, name string) string { return fmt.Sprintf("%q %q", project, name) }

func versionKey(project, name string, version int) string {
	return fmt.Sprintf("%s %d", key(project, name), version)
}
