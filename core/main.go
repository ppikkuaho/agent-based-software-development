// Core is the new version of GUI 2. `core serve` is the program, everything else
// a short call to it. This file is the only place where the parts are put
// together.
package main

import (
	"context"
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
	"core/projects"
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
	if housekeeping.TurnBack(home) {
		return nil
	}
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
		run, ok := p.Machines.Status(a, n)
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
	p.Projects = projects.New(store, func() projects.Orders { return p.Tracker })
	p.Documents = documents.New(p.Projects.Folder)
	p.Housekeeping = housekeeping.New(store, end)
	p.Machines = machines.New(store, machines.Projects{Names: p.Projects.Names, At: p.Projects.Folder, Pages: p.Projects.Pages}, changed)
	p.Agents = agents.New(store, p.Machines, p.Documents, p.Housekeeping, env, rested)
	p.Queue = mergequeue.New(store, p.Machines, p.Housekeeping, changed, p.Projects.Folder)
	p.Tracker = tracker.New(store, p.Agents, p.Documents, look, change)

	err = store.Act(func(a *storage.Act) error {
		p.Projects.Start(a) // first, because the others ask for folders and numbers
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
