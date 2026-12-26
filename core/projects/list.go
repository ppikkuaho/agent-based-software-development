package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// list is the file projects.json, which says what the program has to know about
// each project: {"REPOSITORY": {"folder": "FOLDER", "orders": 8}}. add adds to it,
// and the person may change it by hand. It is read anew for each question, so a
// change counts at once.
type list struct {
	path   string
	coming atomic.Pointer[coming] // what add is about to write; nil: nothing
}

type coming struct{ project, folder string }

type entry struct {
	Folder string // the person's own
	Orders *int   // how many may be under way at once; nil: not said
}

// load gives what the file says, and each entry also as it stands there.
func (l *list) load() (all map[string]entry, asWritten map[string]json.RawMessage, err error) {
	text, err := os.ReadFile(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		text, err = []byte("{}"), nil
	}
	if err == nil {
		err = json.Unmarshal(text, &all)
	}
	if err == nil {
		err = json.Unmarshal(text, &asWritten)
	}
	return all, asWritten, err
}

// read is load for a question, with the project that is coming. A file that cannot be
// understood counts as if it were not there.
func (l *list) read() map[string]entry {
	all, _, err := l.load()
	if err != nil {
		log.Printf("%s counts as if it were not there: %v", l.path, err)
		all = map[string]entry{}
	}
	if c := l.coming.Load(); c != nil {
		all[c.project] = entry{Folder: c.folder}
	}
	return all
}

// add writes the entry of project once first has returned without an error. The file
// comes last and nothing is put back, because somebody may change it by hand while
// first runs; until then the questions have the entry from coming.
func (l *list) add(project, folder string, first func() error) error {
	l.coming.Store(&coming{project, folder})
	defer l.coming.Store(nil)
	if err := first(); err != nil {
		return err
	}
	all, err := l.without(project)
	if err != nil {
		return err
	}
	if all[project], err = json.Marshal(map[string]string{"folder": folder}); err != nil {
		return err
	}
	text, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	// In one step, and on the disk before it: with half a file every project would be gone.
	file, err := os.Create(l.path + ".new")
	if err != nil {
		return err
	}
	_, err = file.Write(append(text, '\n'))
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(l.path+".new", l.path)
}

// without gives the entries as they are written, if project is not among them.
func (l *list) without(project string) (map[string]json.RawMessage, error) {
	all, asWritten, err := l.load()
	if err != nil {
		return nil, fmt.Errorf("%s cannot be understood, and nothing was written to it: %w", l.path, err)
	}
	for other, e := range all {
		if strings.EqualFold(other, project) { // the disk of a Mac takes them for one
			return nil, fmt.Errorf("%s is already the project of %s. Give the new folder another name.", other, e.Folder)
		}
	}
	return asWritten, nil
}

func (l *list) Folder(project string) string { return l.read()[project].Folder }

func (l *list) Orders(project string) int {
	if orders := l.read()[project].Orders; orders != nil {
		return *orders
	}
	return 8
}

func (l *list) Of(folder string) string {
	all := l.read()
	for at := filepath.Clean(folder); ; at = filepath.Dir(at) {
		for project, e := range all {
			if filepath.Clean(e.Folder) == at {
				return project
			}
		}
		if at == filepath.Dir(at) {
			return ""
		}
	}
}
