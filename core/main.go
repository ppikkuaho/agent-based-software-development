// Core is the new version of GUI 2. `core serve` is the program, everything else
// a short call to it. This file is the only place where the parts are put
// together.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"core/agents"
	"core/commands"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/storage"
	"core/tracker"
)

func main() {
	home, err := findHome()
	if err != nil {
		log.Fatal(err)
	}
	socket := filepath.Join(home, "core.sock")
	if len(os.Args) == 2 && os.Args[1] == "serve" {
		if err := serve(home, socket); err != nil {
			log.Fatal(err)
		}
		return
	}
	os.Exit(commands.Call(socket, os.Args[1:], os.Stdin, os.Stdout))
}

// findHome is where the program keeps its things: the records, the parts' files
// and the socket. The path is absolute, because agents get it in other folders.
func findHome() (string, error) {
	if home := os.Getenv("CORE_HOME"); home != "" {
		return filepath.Abs(home)
	}
	user, err := os.UserHomeDir()
	return filepath.Join(user, ".local/share/gui2/core"), err
}

func serve(home, socket string) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	env := []string{
		"CORE_HOME=" + home,
		"PATH=" + filepath.Dir(program) + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	store, err := storage.Open(home)
	if err != nil {
		return err
	}
	ctx, end := context.WithCancel(context.Background())
	defer end()
	known := &projects{path: filepath.Join(home, "projects.json")}

	// What goes upwards or past the table of who may know whom. The parts call
	// these only inside an act, and the first act comes when all parts are made.
	var p commands.Parts
	changed := func(a *storage.Act, n number.N) {
		p.Agents.Changed(a, n)
		p.Queue.Changed(a, n)
		p.Tracker.Changed(a, n)
	}
	rested := func(a *storage.Act, agent string) { p.Tracker.Rested(a, agent) }
	look := func(a *storage.Act, n number.N) (number.State, bool) {
		if item, ok := p.Tracker.Look(a, n); ok {
			return item.State, true
		}
		if change, ok := p.Queue.Look(a, n); ok {
			return change.State, true
		}
		run, ok := p.Machines.Look(a, n)
		return run.State, ok
	}
	change := func(a *storage.Act, n number.N) (tracker.Change, bool) {
		report, ok := p.Queue.Look(a, n)
		if !ok {
			return tracker.Change{}, false
		}
		return tracker.Change{Project: report.Project, OnMain: report.Is == number.Good, Files: report.Files,
			Main: p.Queue.Main(a, report.Project)}, true
	}

	p.Store = store
	p.Project = known.project
	p.Enter = known.enter
	p.Documents = documents.New(store, known.folder)
	p.Housekeeping = housekeeping.New(store, end)
	p.Machines = machines.New(store, changed)
	p.Agents = agents.New(store, p.Machines, p.Documents, p.Housekeeping, env, rested)
	p.Queue = mergequeue.New(store, p.Machines, p.Housekeeping, changed, known.folder)
	p.Tracker = tracker.New(store, p.Agents, p.Documents, look, known.orders, change)

	err = store.Act(func(a *storage.Act) error {
		p.Machines.Start(a)
		p.Agents.Start(a)
		p.Queue.Start(a)
		p.Tracker.Start(a)
		p.Housekeeping.Start(a)
		return nil
	})
	if err != nil {
		return err
	}
	err = commands.Serve(ctx, socket, p)
	// The program ends inside an act, so none is cut off and none can begin any
	// more. The next program gets the records once this one is gone.
	return store.Act(func(*storage.Act) error {
		if err == nil {
			os.Exit(0)
		}
		log.Fatal(err)
		return nil
	})
}

// projects is the file projects.json, which says what the program has to know about
// each project: {"REPOSITORY": {"folder": "FOLDER", "orders": 8}}. enter adds to it,
// and the person may change it by hand. It is read anew for each question, so a
// change counts at once.
type projects struct {
	path     string
	entering sync.Mutex // one enter at a time, or the entry of another could be lost
}

type entry struct {
	Folder string // the person's own
	Orders *int   // how many may be under way at once; nil: not said
}

// load gives what the file says, and each entry also as it stands there.
func (p *projects) load() (all map[string]entry, asWritten map[string]json.RawMessage, err error) {
	text, err := os.ReadFile(p.path)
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

// read is load for a question. A file that cannot be understood counts as if it
// were not there.
func (p *projects) read() map[string]entry {
	all, _, err := p.load()
	if err != nil {
		log.Printf("%s counts as if it were not there: %v", p.path, err)
		return nil
	}
	return all
}

// enter is Enter of commands.Parts.
func (p *projects) enter(name, folder string, fill func(repository string) error) error {
	p.entering.Lock()
	defer p.entering.Unlock()
	repository := filepath.Join(filepath.Dir(p.path), "projects", name+".git")
	if _, err := p.without(repository); err != nil {
		return err
	}
	if err := fill(repository); err != nil {
		return err
	}
	all, err := p.without(repository) // anew: fill is slow, and somebody may have changed the file
	if err != nil {
		return err
	}
	if all[repository], err = json.Marshal(map[string]string{"folder": folder}); err != nil {
		return err
	}
	text, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	// In one step, and on the disk before it: with half a file every project would be gone.
	file, err := os.Create(p.path + ".new")
	if err != nil {
		return err
	}
	_, err = file.Write(append(text, '\n'))
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(p.path+".new", p.path)
}

// without gives the entries as they are written, if repository is not among them.
func (p *projects) without(repository string) (map[string]json.RawMessage, error) {
	all, asWritten, err := p.load()
	if err != nil {
		return nil, fmt.Errorf("%s cannot be understood, and nothing was written to it: %w", p.path, err)
	}
	for project, e := range all {
		if strings.EqualFold(project, repository) { // the disk of a Mac takes them for one
			return nil, fmt.Errorf("%s is already the project of %s. Give the new folder another name.", project, e.Folder)
		}
	}
	return asWritten, nil
}

func (p *projects) folder(project string) string { return p.read()[project].Folder }

func (p *projects) orders(project string) int {
	if orders := p.read()[project].Orders; orders != nil {
		return *orders
	}
	return 8
}

// project gives the project whose folder is the absolute path folder, or else the
// nearest one above it.
func (p *projects) project(folder string) string {
	all := p.read()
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
