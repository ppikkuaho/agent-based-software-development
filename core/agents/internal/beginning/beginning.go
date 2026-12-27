// Package beginning knows what a conversation begins with, and in which words an agent
// hears that one of those texts has changed since. When that is, its caller decides.
package beginning

import (
	"fmt"
	"strings"

	"core/agents/internal/turn"
	"core/documents"
	"core/storage"
)

// Beginning is what a conversation begins with.
type Beginning struct {
	Front string         // the whole text
	Files []string       // the paths whose text belongs behind it
	Known map[string]int // of the steering texts in it and of the text of the role, the version
	Role  string         // the text of the role in it
	Index turn.Index
}

// Edit is the last edit of a steering text.
type Edit struct {
	Name, By string
	Notice   string // tells an agent of it that has not read it
}

// IsRole says whether the project has a role of that name, its own or one that comes with
// the program.
func IsRole(a *storage.Act, d documents.Door, project, name string) bool {
	_, ok := d.Read(a, project, "role "+name, 0)
	return ok
}

// Of puts together the text of the role and, if it is there, the order, behind them the
// texts of Documents that they name. Steering texts come once, last, with their
// versions. Every other name is a path in Files.
func Of(a *storage.Act, d documents.Door, project, role string, order ...string) Beginning {
	var x Beginning
	x.Role, x.Known = roleText(a, d, project, role)
	var steering []attachment
	for _, s := range turn.RoleOf(role).Steering {
		if text, ok := d.Read(a, project, s.Name, 0); ok {
			section := fmt.Sprintf("\n\n%s, version %d\n%s", s.Name, text.Version, text.Text)
			steering = append(steering, attachment{s.Name, section})
			x.Known[s.Name] = text.Version
		}
	}
	texts := append([]string{x.Role}, order...)
	x.Front, x.Files, x.Index = assemble(a, d, project, texts, steering)
	return x
}

type attachment struct{ name, text string }

// WithFiles puts the named documents behind the texts and returns the remaining
// paths and an index for these texts alone: the role may change before the order arrives.
func WithFiles(a *storage.Act, d documents.Door, project string, texts ...string) (body string, files []string, index turn.Index) {
	return assemble(a, d, project, texts, nil)
}

func assemble(a *storage.Act, d documents.Door, project string, texts []string, last []attachment) (
	body string, files []string, index turn.Index) {
	// Name files and count bytes in the UTF-8 that JSON will keep, one replacement per invalid byte.
	asStored := func(text string) string { return string([]rune(text)) }
	parts := make([]string, len(texts))
	for i, text := range texts {
		parts[i] = asStored(text)
	}
	body = strings.Join(parts, "\n\n")
	index = turn.Index{}
	for _, doc := range last { // The versioned copy takes precedence even when the role names it.
		index[doc.name] = [2]int{}
	}
	attach := func(name, text string) {
		start := len(body)
		body += asStored(text)
		index[name] = [2]int{start, len(body)}
	}
	for _, part := range parts {
		for _, name := range named(part) {
			if _, seen := index[name]; seen {
				continue
			}
			if text, ok := d.Read(a, project, name, 0); ok {
				attach(name, "\n\n<file path=\""+name+"\">\n"+text.Text+"\n</file>")
			} else {
				files = append(files, name)
				index[name] = [2]int{}
			}
		}
	}
	for _, doc := range last {
		attach(doc.name, doc.text)
	}
	return body, files, index
}

// roleText gives what every agent of that role is told: the text of the role, and before
// its "## Files" the paragraph "every role".
func roleText(a *storage.Act, d documents.Door, project, name string) (string, map[string]int) {
	role, _ := d.Read(a, project, "role "+name, 0)
	every, _ := d.Read(a, project, "every role", 0) // it comes with the program
	return withEveryRole(role.Text, every.Text), roleVersions(name, role.Version, every.Version)
}

func withEveryRole(role, every string) string {
	start := 0
	for line := range strings.Lines(role) {
		if filesHeading(line) {
			return role[:start] + every + "\n" + role[start:]
		}
		start += len(line)
	}
	return role + "\n" + every
}

// Keep the sum for older programs. Either text can return to version zero, so
// two edits between looks can leave the sum unchanged.
func roleVersions(role string, own, every int) map[string]int {
	return map[string]int{"role " + role: own + every, "every role": every}
}

// Newest gives the versions that Known of a beginning would have now, and the last edit
// of each steering text among them.
func Newest(a *storage.Act, d documents.Door, project, role string) (versions map[string]int, edits []Edit) {
	own, _, _, _ := d.Look(a, project, "role "+role)
	every, _, _, _ := d.Look(a, project, "every role")
	versions = roleVersions(role, own, every)
	for _, s := range turn.RoleOf(role).Steering {
		if version, at, by, ok := d.Look(a, project, s.Name); ok {
			versions[s.Name] = version
			edits = append(edits, Edit{Name: s.Name, By: by, Notice: fmt.Sprintf(notice, s.Called, at.Local().Format("15:04"))})
		}
	}
	return versions, edits
}

// The owner has approved these words. Behind newRole stands the whole text.
const (
	notice  = "[Message from GUI 2, not from an agent or the user]\nThe %s was edited at %s. You have not read the latest version."
	newRole = "[Message from GUI 2, not from an agent or the user]\nThe text of your role has changed. From now on this one counts, in place of the one that you began with:\n"
)

// NewRole tells the text of the role to an agent that began with another one.
func (x Beginning) NewRole() string { return newRole + x.Role }

// EndOfMessage is the line that ends a message of core tell.
const EndOfMessage = "[End of message]"

func filesHeading(line string) bool { return strings.TrimSpace(line) == "## Files" }

// named gives the names below every "## Files" in a text, without a bullet or
// backticks. A section ends at an empty line after its first name, at the next
// heading, or where core tell ends a message.
func named(text string) (names []string) {
	inside, empty := false, false
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "## "), line == EndOfMessage:
			inside, empty = filesHeading(line), true
		case line == "":
			inside = inside && empty
		case inside:
			names, empty = append(names, strings.Trim(strings.TrimPrefix(line, "- "), "`")), false
		}
	}
	return names
}
