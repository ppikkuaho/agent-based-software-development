// Package projects knows which projects there are, where the folder of each one
// is, and how a folder becomes a project.
package projects

import (
	"errors"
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
	Away         string // why this is not its folder now, as "is not there now"; "": it is
}

// Door is all that the other parts know of Projects. To them a project is a name,
// which they pass on and compare.
//
// The folder of a project is the one at the recorded place, as long as it has the mark
// of the project in its Git. Only Begin, Move and the first Start leave that mark.
type Door interface {
	// Begin makes the person's folder, an absolute path, a project. first records in
	// a what the project begins with. Afterwards both are there, or neither, with an
	// error that says what to settle in the folder first, or that it belongs to a
	// project already. If the folder has the history of a project that has no folder now,
	// it can be that one, moved: an error too, with the command for each, unless own says
	// that it is a project of its own. akin are the projects whose history it has. While first runs, the other questions here already know the
	// project. Begin is slow and opens its act itself, so nobody calls it in one. Cut
	// off, the same call finishes it, or finds the project there with what first recorded.
	Begin(folder string, own bool, first func(a *storage.Act, project string) error) (akin []Project, err error)

	// Move makes folder, an absolute path, the folder of the project from now on, and the
	// one before belongs to none. It can be the recorded place, which then gets the mark. An
	// error says why nothing was done: the folder is that of another project, or lacks the
	// history of this one. Move is slow and opens its act itself, so nobody calls it in one.
	Move(project, folder string) error

	// List gives every project, the oldest first. It looks at the disk, so nobody calls
	// it in an act.
	List() []Project

	// Of gives the project whose folder is the absolute path folder, or else the
	// nearest one above it, also through a link. The error says why there is none, and
	// what to do if a project has moved there.
	Of(folder string) (string, error)

	// Folder gives the person's own folder of a project. The error says why it has none
	// now, for whoever can settle that with the user.
	Folder(project string) (string, error)

	// Pages gives the folder for the pages of a project, whose last part is what the user
	// calls the project. It need not be there. In a home of its own, as in a trial, it lies there too.
	Pages(project string) string

	// Names gives every project, the oldest first, and unlike List it asks no disk.
	Names() []string

	// UpdateFile is called once a project's number of orders is recorded, so that a version
	// before, which reads projects.json, finds it too. It opens an act, so nobody calls it in one.
	UpdateFile()

	// Start takes over what an earlier version or the person has changed while this
	// program was away, and marks the folders of projects that a version without marks has
	// left. It is the first in the first act: until then no project is known.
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
	changing     sync.Mutex // one Begin or Move at a time, or two folders of one name could fill the same repository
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

func (d *door) Begin(folder string, own bool, first func(a *storage.Act, project string) error) ([]Project, error) {
	d.changing.Lock()
	defer d.changing.Unlock()
	// Why it has none does not matter: another folder at a recorded place can begin.
	if project, err := d.Of(folder); err == nil {
		return nil, fmt.Errorf("%s belongs to the project %s. Nothing was done, and your text was not handed over. To bring it to the manager, run core open manager in that folder.", folder, project)
	}
	if err := d.separateCheckout(folder); err != nil {
		return nil, err
	}
	akin := d.akin(folder)
	name := filepath.Join(d.repositories, filepath.Base(folder)+".git")
	err := d.free(name)
	if !own && slices.ContainsFunc(akin, func(p Project) bool { return p.Away != "" }) {
		return nil, unclear(folder, akin, err)
	}
	if err == nil {
		err = d.begin(name, folder, first)
	}
	if err != nil {
		return nil, fmt.Errorf("%s is no project yet. %w", folder, err)
	}
	return akin, nil
}

// akin gives the projects whose history folder has. That does not say that it is one of
// them: whatever comes from the same template has the same first commit.
func (d *door) akin(folder string) []Project {
	return slices.DeleteFunc(d.List(), func(p Project) bool { return checkHistory(folder, p.Name) != nil })
}

// unclear is the error for a folder that can be one of akin, moved, or a project of its
// own. taken says why its name is not free for that, if it is not.
func unclear(folder string, akin []Project, taken error) error {
	said := folder + " is no project yet, and nothing was done. It is not clear what it is. Ask the user, unless their words have said it:\n"
	for _, p := range akin {
		if p.Away != "" {
			said += fmt.Sprintf("- The project %s, moved? It has the same history, and %s %s. Then: core projects move %s %s\n",
				p.Name, p.Folder, p.Away, quote(p.Name), quote(folder))
		}
	}
	said += fmt.Sprintf("- Or a project of its own? Then, with the same text on stdin: core new %s own", quote(folder))
	if taken != nil {
		said += fmt.Sprintf("\n  Before that: %v", taken)
	}
	return errors.New(said)
}

// begin does nothing twice, because an earlier one may have been cut off anywhere.
func (d *door) begin(name, folder string, first func(a *storage.Act, project string) error) error {
	if err := makeReady(folder); err != nil {
		return err
	}
	if err := fill(name, folder); err != nil {
		return err
	}
	if err := writeMark(folder, name); err != nil {
		return err
	}
	before := d.get()
	err := d.store.Act(func(a *storage.Act) error {
		d.put(a, project{name, folder, true})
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

func (d *door) Move(name, folder string) error {
	d.changing.Lock()
	defer d.changing.Unlock()
	if _, there := d.find(name); !there {
		return fmt.Errorf("There is no project %s. Nothing was done; core projects has the names.", name)
	}
	mark, err := readMark(folder)
	if err != nil {
		return fmt.Errorf("Nothing was done: %w", err)
	}
	// A recorded place alone is no claim. Even in a copy, another project's mark is.
	marked := same(mark, name)
	for _, p := range d.get() {
		if !marked && same(mark, p.Name) {
			return fmt.Errorf("Nothing was done: %s is the folder of the project %s. If that one lies elsewhere now, move it first.", folder, p.Name)
		}
	}
	if err := checkHistory(folder, name); err != nil {
		return fmt.Errorf("Nothing was done: %w", err)
	}
	// The mark comes first. Cut off after it, the project still has the place before, and
	// the same call finishes it.
	if !marked { // rewriting the right mark would briefly leave readers without it
		if err := writeMark(folder, name); err != nil {
			return fmt.Errorf("Nothing was done: %w", err)
		}
	}
	d.store.Act(func(a *storage.Act) error { d.put(a, project{name, folder, true}); return nil })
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
		if strings.EqualFold(other, name) || same(other, name) { // the disk of a Mac takes them for one
			return fmt.Errorf("%s is already the project of %s. Give the new folder another name.", other, folder)
		}
	}
	return nil
}

func (d *door) List() []Project {
	var all []Project
	for _, p := range d.get() {
		all = append(all, Project{p.Name, p.Folder, p.away()})
	}
	return all
}

func (d *door) Pages(project string) string {
	name := strings.TrimSuffix(filepath.Base(project), ".git")
	user, err := os.UserHomeDir()
	if err == nil && d.repositories == filepath.Join(user, ".local/share/gui2/core/projects") {
		return filepath.Join(user, "Documents/artifacts", name)
	}
	return filepath.Join(d.repositories, "pages", name)
}

func (d *door) Start(a *storage.Act) {
	d.set(records.All(a))
	entries, err := d.file.load()
	if err != nil {
		log.Printf("the projects are those of the records: %v", err)
	} else {
		a.After(d.UpdateFile)
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if entries[name].folder() != "" {
			d.takeOver(a, name, entries[name])
		}
	}
	for _, p := range d.get() {
		if !p.Settled {
			d.settle(a, p)
		}
	}
}

// settle marks the folder of a project that comes from a version without marks, if it can
// be that folder. It asks Git inside the act: it does so once for each project, and until
// Start is done nobody is served.
func (d *door) settle(a *storage.Act, p project) {
	mark, err := readMark(p.Folder)
	if err == nil && mark == "" {
		if err = checkHistory(p.Folder, p.Name); err == nil {
			err = writeMark(p.Folder, p.Name)
		}
	}
	p.Settled = true
	d.put(a, p)
	if none := p.none(); none != nil {
		log.Print(errors.Join(none, err))
	}
}

// takeOver has the entry of a new project count. For a known one the records count, and
// the log says where somebody has changed the file by hand.
func (d *door) takeOver(a *storage.Act, name string, e fields) {
	known, there := d.find(name)
	if !there {
		d.put(a, project{Name: name, Folder: e.folder()})
		if err := d.orders().SetOrders(a, name, e.orders()); err != nil {
			log.Printf("%s: the number of builders for %s does not count: %v", d.file, name, err)
		}
		return
	}
	if e.folder() != known.Folder {
		log.Printf("%s: the folder %s for %s does not count, but %s in the records; core projects move changes it", d.file, e.folder(), name, known.Folder)
	}
	if n := d.orders().Orders(a, name); n != e.orders() {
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
			entries[p.Name].set(p.Folder, d.orders().Orders(a, p.Name))
		}
		return nil
	})
	if err := d.file.save(entries); err != nil {
		log.Printf("a version before would not know all projects as they are: %v", err)
	}
}
