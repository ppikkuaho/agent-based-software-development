// Package projects knows which projects there are, where the folder of each one
// is, and how a folder becomes a project.
package projects

import (
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"core/storage"
)

// Project is one project as List gives it. Name is what the other parts call it.
type Project struct {
	Name, Folder string
	There        bool // whether the folder is there now
}

// Door is all that the other parts know of Projects. To them a project is a name,
// which they pass on and compare.
type Door interface {
	// Begin makes the person's folder, an absolute path, a project. first records in
	// a what the project begins with. Afterwards both are there, or neither, with an
	// error that says what to settle in the folder first, or that it belongs to a
	// project already. While first runs, the other questions here already know the
	// project. Begin is slow and opens its act itself, so nobody calls it in one. Cut
	// off, the same call finishes it, or finds the project there with what first recorded.
	Begin(folder string, first func(a *storage.Act, project string) error) error

	// List gives every project, the oldest first. It looks at the disk, so nobody calls
	// it in an act.
	List() []Project

	// Of gives the project whose folder is the absolute path folder, or else the
	// nearest one above it. "": there is none.
	Of(folder string) string

	// Folder gives the person's own folder of a project. "": there is no such project.
	Folder(project string) string

	// UpdateFile is called once a project's number of orders is recorded, so that a version
	// before, which reads projects.json, finds it too. It opens an act, so nobody calls it in one.
	UpdateFile()

	// Start takes over what an earlier version or the person has changed while this
	// program was away. It is the first in the first act: until then no project is known.
	Start(a *storage.Act)
}

// Orders is where the number of orders of each project is kept.
type Orders interface {
	Orders(a *storage.Act, project string) int
	SetOrders(a *storage.Act, project string, n int) error
}

type door struct {
	store        *storage.Store
	orders       func() Orders
	repositories string     // the folder with the repository of each project
	beginning    sync.Mutex // one Begin at a time, or two folders of one name could fill the same repository
	writing      sync.Mutex // one after the other reads the records and writes the file, so the newest comes last
	file         file
	list
}

// New makes the part. orders is asked only once all parts are made.
func New(s *storage.Store, orders func() Orders) Door {
	folder := s.Folder("projects")
	d := &door{store: s, orders: orders, repositories: folder, file: file(folder + ".json")}
	d.set(nil)
	return d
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
	name := filepath.Join(d.repositories, filepath.Base(folder)+".git")
	if err := d.free(name); err != nil {
		return err
	}
	if err := makeReady(folder); err != nil {
		return err
	}
	if err := addPrinciples(folder); err != nil {
		return err
	}
	if err := fill(name, folder); err != nil {
		return err
	}
	before := d.get()
	err := d.store.Act(func(a *storage.Act) error {
		d.put(a, project{name, folder})
		return first(a, name)
	})
	if err != nil {
		d.set(before)
		return err
	}
	// After the act: an entry without it would be taken in at the next start, as a
	// project without what first records.
	d.UpdateFile()
	return nil
}

// free returns an error if there is a project of that name, also if only the file has it.
func (d *door) free(name string) error {
	entries, err := d.file.load()
	if err != nil {
		return err
	}
	folders := map[string]string{}
	for other, e := range entries {
		folders[other] = e.folder()
	}
	for _, p := range d.get() {
		folders[p.Name] = p.Folder
	}
	for other, folder := range folders {
		if strings.EqualFold(other, name) { // the disk of a Mac takes them for one
			return fmt.Errorf("%s is already the project of %s. Give the new folder another name.", other, folder)
		}
	}
	return nil
}

func (d *door) List() []Project {
	var all []Project
	for _, p := range d.get() {
		about, err := os.Stat(p.Folder)
		all = append(all, Project{p.Name, p.Folder, err == nil && about.IsDir()})
	}
	return all
}

func (d *door) Start(a *storage.Act) {
	d.set(records.All(a))
	entries, err := d.file.load()
	if err != nil {
		log.Printf("the projects are those of the records: %v", err)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if entries[name].folder() != "" {
			d.takeOver(a, name, entries[name])
		}
	}
	a.After(d.UpdateFile)
}

// takeOver has the entry of a new project count in full, and that of a known one only
// for its folder: nobody but the person changes that, and there is no other way to say
// that it was moved.
func (d *door) takeOver(a *storage.Act, name string, e fields) {
	known, there := d.find(name)
	if folder := e.folder(); folder != known.Folder {
		d.put(a, project{name, folder})
		if there {
			log.Printf("%s: the folder of %s is %s from now on, and was %s", d.file, name, folder, known.Folder)
		}
	}
	if !there {
		if err := d.orders().SetOrders(a, name, e.orders()); err != nil {
			log.Printf("%s: the number of builders for %s does not count: %v", d.file, name, err)
		}
	} else if n := d.orders().Orders(a, name); n != e.orders() {
		log.Printf("%s: %d builders for %s do not count, but the %d in the records; core builders changes them", d.file, e.orders(), name, n)
	}
}

// UpdateFile brings what is recorded into the file, where all else stays. An error only
// goes to the log: the records have everything, and the next change or start tries again.
func (d *door) UpdateFile() {
	d.writing.Lock()
	defer d.writing.Unlock()
	entries, err := d.file.load()
	if err != nil {
		log.Print(err)
		return
	}
	d.store.Act(func(a *storage.Act) error {
		for _, p := range records.All(a) {
			if entries[p.Name] == nil {
				entries[p.Name] = fields{}
			}
			entries[p.Name]["folder"], entries[p.Name]["orders"] = p.Folder, d.orders().Orders(a, p.Name)
		}
		return nil
	})
	if err := d.file.save(entries); err != nil {
		log.Printf("a version before would not know all projects as they are: %v", err)
	}
}
