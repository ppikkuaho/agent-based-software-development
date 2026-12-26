package projects

import (
	"path/filepath"
	"sync/atomic"

	"core/storage"
)

// project is what is recorded of one, by Name, the path of its repository.
type project struct{ Name, Folder string }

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

func (l *list) Folder(name string) string {
	p, _ := l.find(name)
	return p.Folder
}

func (l *list) Of(folder string) string {
	all := l.get()
	for at := filepath.Clean(folder); ; at = filepath.Dir(at) {
		for _, p := range all {
			if filepath.Clean(p.Folder) == at {
				return p.Name
			}
		}
		if at == filepath.Dir(at) {
			return ""
		}
	}
}
