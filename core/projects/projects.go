// Package projects knows which projects there are, where the folder of each one
// is, and how a folder becomes a project.
package projects

import (
	"fmt"
	"path/filepath"
	"sync"

	"core/storage"
)

// Door is all that the other parts know of Projects. To them a project is a name,
// which they pass on and compare.
type Door interface {
	// Begin makes the person's folder, an absolute path, a project. first records in
	// a what the project begins with. Afterwards both are there, or neither, with an
	// error that says what to settle in the folder first, or that it belongs to a
	// project already. While first runs, the other questions here already know the
	// project. Begin is slow and opens its act itself, so nobody calls it in one. Cut
	// off, the same call finishes it; only if the program is killed just before the act
	// is recorded, the project is there without what first recorded, and is refused.
	Begin(folder string, first func(a *storage.Act, project string) error) error

	// Of gives the project whose folder is the absolute path folder, or else the
	// nearest one above it. "": there is none.
	Of(folder string) string

	// Folder gives the person's own folder of a project. "": there is no such project.
	Folder(project string) string

	// Orders says how many orders may be under way at once in a project.
	Orders(project string) int
}

type door struct {
	store        *storage.Store
	repositories string     // the folder with the repository of each project
	beginning    sync.Mutex // one Begin at a time, or two folders of one name could fill the same repository
	list
}

// New makes the part.
func New(s *storage.Store) Door {
	folder := s.Folder("projects")
	return &door{store: s, repositories: folder, list: list{path: folder + ".json"}}
}

func (d *door) Begin(folder string, first func(a *storage.Act, project string) error) error {
	d.beginning.Lock()
	defer d.beginning.Unlock()
	if project := d.Of(folder); project != "" {
		return fmt.Errorf("%s belongs to the project %s. Nothing was done, and your text was not handed over. To bring it to the manager, run core open manager in that folder.", folder, project)
	}
	if err := d.begin(folder, first); err != nil {
		return fmt.Errorf("%s is no project yet. %w", folder, err)
	}
	return nil
}

// begin does nothing twice, because an earlier one may have been cut off anywhere.
func (d *door) begin(folder string, first func(a *storage.Act, project string) error) error {
	project := filepath.Join(d.repositories, filepath.Base(folder)+".git")
	if _, err := d.without(project); err != nil {
		return err
	}
	if err := makeReady(folder); err != nil {
		return err
	}
	if err := addPrinciples(folder); err != nil {
		return err
	}
	if err := fill(project, folder); err != nil {
		return err
	}
	return d.store.Act(func(a *storage.Act) error {
		return d.add(project, folder, func() error { return first(a, project) })
	})
}
