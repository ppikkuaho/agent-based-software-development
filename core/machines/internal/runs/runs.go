// Package runs has the records of all runs. It decides which one gets a place and
// what it means when a place is gone.
package runs

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"core/machines/internal/folders"
	"core/machines/internal/holder"
	"core/machines/internal/places"
	"core/number"
	"core/storage"
)

// Folder is the name of a folder to work in. Only Machines knows the place.
type Folder string

// How says where a command runs.
type How int

const (
	InIt   How = iota // where the folder is, and what it changes there stays
	OnCopy            // on any machine with room, and nothing in the folder changes
)

// Report is how a run stands.
type Report struct {
	number.State
	Where  string
	Since  time.Time
	Starts int // more than one if a machine was taken back and the run made again
	Exit   int
	Output string
	Used   holder.Used
}

// folder is what Folder was asked for. Until somebody works in it, a copy of it is
// a copy of Commit, and it need not be laid out here.
type folder struct {
	Project, Name, Commit string
	Worked                bool
}

// run is all that is recorded of one. It is under way, or has been, if Since is set.
type run struct {
	N            number.N
	Project      string
	Folder       Folder
	Command      string
	How          How
	Check        bool   // a copy of the commit that its folder was given, where nobody has worked
	Commit       string // of a copy, the same each time that it is made again
	Place, Where string // the ID and the machine
	Since        time.Time
	Limit        time.Duration // of its own; 0 is that of the project
	Starts       int
	Stopped      bool
	State        number.State // while it is open, Why is what it waits for
	Exit         int
	Used         holder.Used
}

var (
	named = storage.Of[folder]("machines", "folder")
	all   = storage.Of[run]("machines", "run")
	free  = storage.Of[int]("machines", "leave free") // one, with the key "": percent of this Mac
)

// Runs is the door of Machines; what it does is described there.
type Runs struct {
	store   *storage.Store
	changed func(a *storage.Act, n number.N)
	folders *folders.Folders
	places  *places.Places
	outputs string
	waits   chan waiting
}

// Patience is how long a check waits before it takes the place of a long run: a place that
// has ended because it was idle is back sooner. Only a test sets it.
var Patience = 5 * time.Minute

// waiting is a copy that waits for a place. over is closed once it has one or is stopped.
type waiting struct {
	n     number.N
	need  places.Need
	since time.Time
	over  chan bool
}

func New(s *storage.Store, changed func(a *storage.Act, n number.N)) (*Runs, error) {
	own := s.Folder("machines")
	p, err := places.New(own)
	if err != nil {
		return nil, err
	}
	outputs := filepath.Join(own, "output")
	r := &Runs{s, changed, folders.New(own), p, outputs, make(chan waiting)}
	go r.serve()
	return r, os.MkdirAll(outputs, 0700)
}

func (r *Runs) Folder(a *storage.Act, project, name, commit string) Folder {
	f := Folder(project + "//" + name) // No path has two slashes, so no two folders share a name.
	if _, ok := named.Get(a, f); !ok {
		named.Put(a, f, folder{Project: project, Name: name, Commit: commit})
	}
	return f
}

func (r *Runs) Run(a *storage.Act, f Folder, command string, how How, limit time.Duration) number.N {
	from, _ := named.Get(a, f)
	x := run{N: a.Number(), Project: from.Project, Folder: f, Command: command, How: how, Limit: limit}
	if how == InIt {
		from.Worked = true
		named.Put(a, f, from)
	} else if !from.Worked {
		x.Commit, x.Check = from.Commit, from.Commit != ""
	}
	all.Put(a, x.N, x)
	a.After(func() { r.forward(x.N) })
	return x.N
}

func (r *Runs) Look(a *storage.Act, n number.N) (Report, bool) {
	x, ok := all.Get(a, n)
	output, _ := os.ReadFile(r.output(n)) // There is none before it has begun.
	return Report{x.State, x.Where, x.Since, x.Starts, x.Exit, string(output), x.Used}, ok
}

func (r *Runs) Stop(a *storage.Act, n number.N) {
	x, ok := all.Get(a, n)
	if !ok || x.State.Is != number.Open {
		return
	}
	x.Stopped = true
	all.Put(a, n, x)
	if x.Since.IsZero() {
		return // forward sees it before it follows the run.
	}
	a.After(func() { // forward may be following the run already, and looks again only after its end.
		for {
			place, there, _ := r.places.Find(x.Place)
			if !there || holder.Stop(place.Socket, n) == nil {
				return
			}
			time.Sleep(time.Second)
		}
	})
}

func (r *Runs) LeaveFree(a *storage.Act, percent int) { free.Put(a, "", percent) }

func (r *Runs) Start(a *storage.Act) {
	for _, x := range all.All(a) {
		if x.State.Is == number.Open {
			a.After(func() { r.forward(x.N) })
		}
	}
}

// forward takes a run to its end. Each step begins with what is recorded, so after
// a restart the next one is the same as without it. If something is in the way of
// a step, that is recorded, and the step is taken again.
func (r *Runs) forward(n number.N) {
	for {
		var x run
		r.act(func(a *storage.Act) { x, _ = all.Get(a, n) })
		if x.State.Is != number.Open {
			return
		}
		if err := r.step(x); err != nil {
			if err.Error() != x.State.Why {
				r.record(n, func(x *run) { x.State.Why = err.Error() })
			}
			time.Sleep(time.Second)
		}
	}
}

func (r *Runs) step(x run) error {
	begun := !x.Since.IsZero()
	place, there, usedUp := r.places.Find(x.Place)
	switch {
	case x.Stopped && !begun:
		if there { // It may have begun without a record of it.
			holder.Stop(place.Socket, x.N)
		}
		r.end(x.N, "stopped")
		return nil
	case x.How == OnCopy && x.Commit == "": // before a place, because whoever asked works on while it waits
		r.take(x)
		return nil
	case x.Place == "" && x.How == InIt:
		place, err := r.places.Here()
		if err == nil {
			r.record(x.N, func(x *run) { x.Place = place.ID })
		}
		return err
	case x.Place == "":
		r.await(x)
		return nil
	case !there && begun && x.How == OnCopy && usedUp:
		return r.usedUp(x.N)
	case !there:
		r.lost(x)
		return nil
	case !begun:
		return r.begin(x, place)
	case x.Stopped:
		if err := holder.Stop(place.Socket, x.N); err != nil {
			return err
		}
	}
	return r.follow(x.N, place)
}

// take records the folder as it is, for the copy. What Git says against the folder
// ends the run, because it would say so each time.
func (r *Runs) take(x run) {
	path, err := r.path(x)
	if err == nil {
		x.Commit, err = r.folders.AsItIs(path)
	}
	if err != nil {
		r.end(x.N, err.Error())
		return
	}
	r.record(x.N, func(now *run) { now.Commit = x.Commit })
}

// path is where the folder of a run lies. It is made if it is not there yet.
func (r *Runs) path(x run) (string, error) {
	var from folder
	r.act(func(a *storage.Act) { from, _ = named.Get(a, x.Folder) })
	return r.folders.Make(from.Project, from.Name, from.Commit)
}

// await returns when serve has given the copy a place, or when it is stopped. A check
// can use only what its project says, all others any place.
func (r *Runs) await(x run) {
	w := waiting{n: x.N, need: places.Need{Check: x.Check, Long: x.Limit != 0}, since: time.Now(), over: make(chan bool)}
	if x.Check {
		says, err := r.folders.Settings(x.Project, x.Commit)
		if err != nil {
			r.end(x.N, err.Error())
			return
		}
		w.need.On = says.On
	}
	r.waits <- w
	<-w.over
}

// serve gives places to all copies that wait: when another comes, and once a second.
func (r *Runs) serve() {
	here := map[number.N]waiting{}
	for {
		select {
		case w := <-r.waits:
			here[w.n] = w
		case <-time.After(time.Second):
		}
		if len(here) > 0 {
			r.round(here)
		}
	}
}

// round goes once through the copies that wait, checks before all others, those with
// a limit of their own last, and among each the lower number first. A check for which
// there has been no place for as long as Patience gets that of a long run, which waits
// anew. Whoever need not wait any longer leaves here.
func (r *Runs) round(here map[number.N]waiting) {
	var checks, others, long []run
	taken, percent := map[string]bool{}, 0
	begun := map[string]number.N{} // the long runs that a check can end, by their places
	r.act(func(a *storage.Act) {
		percent, _ = free.Get(a, "") // 0 until somebody has said it
		for _, x := range all.All(a) {
			switch {
			case x.State.Is != number.Open || x.How != OnCopy:
			case x.Place != "":
				taken[x.Place] = x.Limit != 0
				if x.Limit != 0 && !x.Since.IsZero() { // One that is just beginning would end the check.
					begun[x.Place] = x.N
				}
			case x.Limit != 0:
				long = append(long, x)
			case x.Check:
				checks = append(checks, x)
			default:
				others = append(others, x)
			}
		}
	})
	nothing := map[places.Need]string{} // for each need that has given nothing: what waits for it says so
	for _, x := range slices.Concat(checks, others, long) {
		w, ok := here[x.N]
		if !ok {
			return // It is on its way here, or to its end, and no later one goes before it.
		}
		if !x.Stopped && nothing[w.need] == "" {
			place, why := r.places.Free(w.need, percent, taken)
			if place.ID == "" && x.Check && len(begun) > 0 && time.Since(w.since) >= Patience {
				others := maps.Clone(taken)
				maps.DeleteFunc(others, func(id string, _ bool) bool { return begun[id] != 0 })
				place, _ = r.places.Free(w.need, percent, others)
			}
			// One that has come only since another was refused is for that one, if it serves it.
			held := false
			for refused := range nothing {
				held = held || r.places.Serves(place.Machine, refused)
			}
			if place.ID != "" && !held {
				taken[place.ID], x.Place = w.need.Long, place.ID
				r.give(x.N, place, begun[place.ID])
				delete(begun, place.ID)
			} else {
				nothing[w.need] = "waits for a place"
				if w.need.On != "" {
					nothing[w.need] += " on " + w.need.On
				}
				if why != "" {
					nothing[w.need] += ": " + why
				}
			}
		}
		if x.Stopped || x.Place != "" {
			delete(here, x.N)
			close(w.over)
		} else if x.State.Why != nothing[w.need] {
			r.record(x.N, func(x *run) { x.State.Why = nothing[w.need] })
		}
	}
}

// give records that the copy has the place, and that the long run in it, if any, waits anew.
func (r *Runs) give(n number.N, place places.Place, long number.N) {
	r.act(func(a *storage.Act) {
		if x, ok := all.Get(a, long); ok && x.State.Is == number.Open {
			x.waitAnew()
			all.Put(a, long, x)
		}
		x, _ := all.Get(a, n)
		x.Place = place.ID
		all.Put(a, n, x)
	})
	if long != 0 {
		holder.Stop(place.Socket, long) // If this fails, the next copy in the place ends it.
	}
}

// begin has the place begin the run. What Git says against its folder, or
// a project.json with a fault, ends it, because it would be so each time.
func (r *Runs) begin(x run, place places.Place) error {
	job := holder.Job{N: x.N, Project: x.Project, Command: x.Command}
	from := x.Project // It has the commit of a check, for which no folder is laid out.
	if !x.Check {
		path, err := r.path(x)
		if err != nil {
			r.end(x.N, err.Error())
			return nil
		}
		job.Folder, from = path, folders.Repository(path)
	}
	if x.How == InIt {
		folders.Forward(x.Project, job.Folder)
	} else {
		if err := place.Bring(x.Project, from, x.Commit); err != nil {
			return err
		}
		job.Repository, job.Commit = place.Repository, x.Commit
		says, err := r.folders.Settings(from, x.Commit)
		if err != nil {
			r.end(x.N, err.Error())
			return nil
		}
		job.Prepare, job.Limit = says.Prepare, says.Limit
		if x.Limit != 0 {
			job.Limit = int(math.Ceil(x.Limit.Seconds())) // To the holder 0 is no limit.
		}
	}
	// Follow goes on behind what is in the file, and that may be of an earlier try.
	if err := os.Remove(r.output(x.N)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := holder.Begin(place.Socket, job); err != nil {
		return err
	}
	r.record(x.N, func(x *run) {
		x.State.Why, x.Where, x.Since = "", place.Machine, time.Now()
		x.Starts++
	})
	return nil
}

// follow records the end of the run, unless a check has taken its place meanwhile.
func (r *Runs) follow(n number.N, place places.Place) error {
	end, err := holder.Follow(place.Socket, n, r.output(n))
	if err != nil {
		return err
	}
	r.record(n, func(x *run) {
		if x.Place != place.ID {
			return
		}
		x.State, x.Exit, x.Used = number.State{Is: number.Good}, end.Exit, end.Used
		if end.Exit != 0 {
			x.State = number.State{Is: number.Bad, Why: fmt.Sprint("exit ", end.Exit)}
		}
	})
	return nil
}

// lost is what follows when the place is gone. A copy harms nobody and is made
// again. A turn has changed its folder; whoever wanted it decides how to go on.
func (r *Runs) lost(x run) {
	if x.How == InIt {
		r.end(x.N, "broken off")
		return
	}
	r.record(x.N, (*run).waitAnew)
}

func (x *run) waitAnew() { x.Place, x.Where, x.Since = "", "", time.Time{} }

// usedUp ends a copy that took its place with it. It would do so in every place.
func (r *Runs) usedUp(n number.N) error {
	const why = "it used more memory than its place has"
	output, err := os.OpenFile(r.output(n), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	if _, err := fmt.Fprintf(output, "\ncore: %s\n", why); err != nil {
		return err
	}
	r.end(n, why)
	return nil
}

// end makes a run bad that the holder says nothing of.
func (r *Runs) end(n number.N, why string) {
	r.record(n, func(x *run) {
		x.State = number.State{Is: number.Bad, Why: why}
		if !x.Since.IsZero() {
			x.Used.Took = time.Since(x.Since)
		}
	})
}

// record changes what is recorded of an open run now; Stop may have written since
// it was read. Every end comes through here, and is told in the same act.
func (r *Runs) record(n number.N, change func(x *run)) {
	r.act(func(a *storage.Act) {
		x, _ := all.Get(a, n)
		change(&x)
		all.Put(a, n, x)
		if x.State.Is != number.Open {
			r.changed(a, n)
		}
	})
}

func (r *Runs) act(do func(a *storage.Act)) {
	r.store.Act(func(a *storage.Act) error { do(a); return nil })
}

func (r *Runs) output(n number.N) string { return filepath.Join(r.outputs, fmt.Sprint(n)) }
