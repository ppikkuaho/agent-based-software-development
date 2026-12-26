package projects

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	"core/storage"
)

// project is what is recorded of one, by Name, the path of its repository.
type project struct {
	Name, Folder string
	// Settled: a start, Begin or Move has decided about the mark. Without it the project
	// comes from a version that knows no mark, and the next start decides.
	Settled bool
}

var records = storage.Of[project]("projects", "project")

// list is every project, the oldest first, as the records have them. It is in memory
// because most questions come without an act, some of them inside one. A
// slice in it is never changed, only replaced.
type list struct{ all atomic.Pointer[[]project] }

func (l *list) set(all []project) { l.all.Store(&all) }

func (l *list) get() []project { return *l.all.Load() }

// put records p, in place of the one of that name, and has it in the list from now on.
func (l *list) put(a *storage.Act, p project) {
	records.Put(a, p.Name, p)
	l.set(records.All(a))
}

// find gives the project of that name. False: there is none.
func (l *list) find(name string) (project, bool) {
	for _, p := range l.get() {
		if p.Name == name {
			return p, true
		}
	}
	return project{}, false
}

func (l *list) Folder(name string) (string, error) {
	p, there := l.find(name)
	if !there {
		return "", fmt.Errorf("There is no project %s.", name)
	}
	if err := p.none(); err != nil {
		return "", err
	}
	return p.Folder, nil
}

func (l *list) Names() (all []string) {
	for _, p := range l.get() {
		all = append(all, p.Name)
	}
	return all
}

func (l *list) Of(folder string) (string, error) {
	all := l.get()
	// The way upwards from a link leads past the project that its target lies in.
	at, err := filepath.EvalSymlinks(folder)
	if err != nil { // a folder that is not there is known by its path
		at = filepath.Clean(folder)
	}
	for ; ; at = filepath.Dir(at) {
		var none error
		for _, p := range all { // two can have the same place, and the mark says whose folder it is
			if !same(filepath.Clean(p.Folder), at) {
				continue
			}
			if none = p.none(); none == nil {
				return p.Name, nil
			}
		}
		if none != nil {
			return "", none
		}
		if at == filepath.Dir(at) {
			return "", noProject(folder, all)
		}
	}
}

// noProject is the error for a folder that lies in none of all. It names each one that has
// no folder now, because a folder that has moved is noticed here. Each command ends its
// line, so that it can be copied whatever the caller adds behind the error.
func noProject(folder string, all []project) error {
	said, moved := folder+" belongs to no project.", ""
	for _, p := range all {
		if why := p.away(); why != "" {
			moved += fmt.Sprintf("\nThe project %s has no folder now: %s %s. If this is it, moved, which the user knows: core projects move %s %s",
				p.Name, p.Folder, why, quote(p.Name), quote(folder))
		}
	}
	if moved != "" {
		said += moved + "\nIf not, it belongs to none."
	}
	return errors.New(said)
}

// quote makes a path one word of a command.
func quote(path string) string { return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'" }
