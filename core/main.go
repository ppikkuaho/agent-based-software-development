// Core is the new version of GUI 2. `core serve` is the program, everything else
// a short call to it. This file is the only place where the parts are put
// together.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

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
	known := projects(filepath.Join(home, "projects.json"))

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
		c := tracker.Change{Project: report.Project, OnMain: report.Is == number.Good}
		if c.OnMain { // Until then report.Files are those in conflict.
			c.Files = report.Files
		}
		if main := p.Queue.Main(a, report.Project); main.Is == number.Bad {
			c.Red = main.Why
		}
		return c, true
	}

	p.Store = store
	p.Project = known.project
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

// projects is the path of projects.json, which says what the program has to know
// about each project: {"REPOSITORY": {"folder": "FOLDER", "orders": 8}}. It is
// written by hand and read anew for each question, so a change counts at once.
type projects string

type entry struct {
	Folder string // the person's own
	Orders *int   // how many may be under way at once; nil: not said
}

// read gives what the file says. One that cannot be understood counts as if it
// were not there.
func (p projects) read() map[string]entry {
	text, err := os.ReadFile(string(p))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var all map[string]entry
	if err == nil {
		err = json.Unmarshal(text, &all)
	}
	if err != nil {
		log.Printf("%s counts as if it were not there: %v", p, err)
		return nil
	}
	return all
}

func (p projects) folder(project string) string { return p.read()[project].Folder }

func (p projects) orders(project string) int {
	if orders := p.read()[project].Orders; orders != nil {
		return *orders
	}
	return 8
}

// project gives the project whose folder is the absolute path folder, or else the
// nearest one above it.
func (p projects) project(folder string) string {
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
