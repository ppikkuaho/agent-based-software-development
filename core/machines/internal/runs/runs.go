// Package runs has the records of all runs. It says who waits for a place, and decides
// what it means when one is gone.
package runs

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"time"

	"core/machines/internal/box"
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
	Check             // on a copy too, but of the commit that the folder was given
)

// Report is how a run stands.
type Report struct {
	number.State
	Project string
	Unsaved bool
	Where   string
	Since   time.Time
	Starts  int // more than one if a machine was taken back and the run made again
	Exit    int
	Output  string
	Used    holder.Used
}

// folder is what Folder was asked for.
type folder struct{ Project, Name, Commit string }

// run is all that is recorded of one. It is under way, or has been, if Since is set.
type run struct {
	N            number.N
	Project      string
	Folder       Folder
	Command      string
	How          How    // of a check OnCopy, because the version before knows no third
	Check        bool   // a copy of the commit that its folder was given, which is not laid out
	Commit       string // of a copy, the same each time that it is made again
	Place, Where string // the ID and the machine
	Since        time.Time
	Limit        time.Duration // of its own; 0 is that of the project
	Lasts        time.Duration // how long a copy may, whoever set the limit; 0 before await, and in records of the version before
	Starts       int
	Stopped      bool
	State        number.State // while it is open, Why is what it waits for
	Exit         int
	Used         holder.Used
}

var (
	named = storage.Of[folder]("machines", "folder")
	all   = storage.Of[run]("machines", "run")
	open  = all.Where(func(x run) bool { return x.State.Is == number.Open })
	free  = storage.Of[int]("machines", "leave free")     // one, with the key "": percent of this Mac
	freed = storage.Of[Free]("machines", "who left free") // one, with the key "", beside free: an older version knows only that
)

// Free is how much of this Mac stays free, and who has set that.
type Free struct {
	Percent int
	By      string // "": nobody has set it, or an older version, which does not record it
	ByUser  bool
	Since   time.Time
}

// Runs is the door of Machines; what it does is described there.
type Runs struct {
	store   *storage.Store
	changed func(a *storage.Act, n number.N)
	folders *folders.Folders
	places  *places.Places
	box     *box.Box
	outputs string
	waits   chan waiting
}

// waiting is a copy that waits for a place. over is closed once it has one or is stopped.
type waiting struct {
	n     number.N
	on    string // the kind of machine that it needs; empty: any
	since time.Time
	over  chan bool
}

func New(s *storage.Store, projects box.Projects, changed func(a *storage.Act, n number.N)) (*Runs, error) {
	own := s.Folder("machines")
	p, err := places.New(own)
	if err != nil {
		return nil, err
	}
	outputs := filepath.Join(own, "output")
	r := &Runs{s, changed, folders.New(own), p, box.New(own, projects), outputs, make(chan waiting)}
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
	if how == Check {
		x.How, x.Check, x.Commit = OnCopy, true, from.Commit
	}
	all.Put(a, x.N, x)
	a.After(func() { r.forward(x.N) })
	return x.N
}

func (r *Runs) Box(a *storage.Act, f Folder, own ...string) []string {
	from, _ := named.Get(a, f)
	return r.box.Words(from.Project, append(own, r.folders.Path(from.Project, from.Name))...)
}

func (r *Runs) BoxAt(project, folder string) []string {
	// Git itself is not asked where its folder begins: a setting there can name another.
	for at := folder; at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return r.box.Words(project, at)
		}
	}
	return r.box.Words(project, folder)
}

func (r *Runs) BoxStands() string { return r.box.Stands() }

func (r *Runs) Status(a *storage.Act, n number.N) (Report, bool) {
	x, ok := all.Get(a, n)
	return Report{State: x.State, Project: x.Project, Where: x.Where, Since: x.Since,
		Unsaved: x.How == OnCopy && !x.Check && x.Commit == "",
		Starts:  x.Starts, Exit: x.Exit, Used: x.Used}, ok
}

func (r *Runs) Look(a *storage.Act, n number.N) (Report, bool) {
	report, ok := r.Status(a, n)
	output, err := os.ReadFile(r.output(n))
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // There is none before it has begun.
		output = fmt.Appendf(output, "\ncore: %v\n", err)
	}
	report.Output = string(output)
	return report, ok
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
			time.Sleep(places.Beat)
		}
	})
}

func (r *Runs) LeaveFree(a *storage.Act, percent int, by string, byUser bool) {
	free.Put(a, "", percent)
	freed.Put(a, "", Free{percent, by, byUser, time.Now()})
}

func (r *Runs) Free(a *storage.Act) Free {
	percent, _ := free.Get(a, "") // 0 until somebody has said it
	is, _ := freed.Get(a, "")
	if is.Percent != percent { // an older version has changed it since
		return Free{Percent: percent}
	}
	return is
}

func (r *Runs) Start(a *storage.Act) {
	for _, x := range open.All(a) {
		a.After(func() { r.forward(x.N) })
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
			time.Sleep(places.Beat)
		}
	}
}

func (r *Runs) step(x run) error {
	begun := !x.Since.IsZero()
	place, there, usedUp := r.places.Find(x.Place)
	switch {
	case x.Stopped && !begun:
		if there {
			// The holder may have seen Begin. Stop is best effort here:
			// without a recorded start there is no confirmed run to follow.
			if err := holder.Stop(place.Socket, x.N); err != nil {
				log.Printf("precautionary stop of run %d: %v", x.N, err)
			}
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
		return r.lost(x, place)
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
		x.Commit, err = r.folders.AsItIs(path, r.box.Words(x.Project, path))
	}
	if err != nil {
		r.end(x.N, err.Error())
		return
	}
	r.record(x.N, func(now *run) {
		if !now.Stopped { // After Stop the folder may already have changed.
			now.Commit = x.Commit
		}
	})
}

// path is where the folder of a run lies. It is made if it is not there yet.
func (r *Runs) path(x run) (string, error) {
	var from folder
	r.act(func(a *storage.Act) { from, _ = named.Get(a, x.Folder) })
	return r.folders.Make(from.Project, from.Name, from.Commit)
}

// await returns when serve has given the copy a place, or when it is stopped. The
// project says on which kind of machine its checks run, and how long a copy may last;
// that needs Git, so it is asked once, before the round.
func (r *Runs) await(x run) {
	from, err := r.repository(x)
	if err != nil {
		r.end(x.N, err.Error())
		return
	}
	says, err := r.settings(x, from)
	if err != nil {
		r.end(x.N, err.Error())
		return
	}
	r.record(x.N, func(x *run) { x.Lasts = time.Duration(says.Limit) * time.Second })
	w := waiting{n: x.N, since: time.Now(), over: make(chan bool)}
	if x.Check {
		w.on = says.On
	}
	r.waits <- w
	<-w.over
}

// settings are those of the project for a copy, with the copy's own limit if it has one.
func (r *Runs) settings(x run, from string) (folders.Settings, error) {
	says, err := r.folders.Settings(from, x.Commit)
	if err != nil {
		return folders.Settings{}, err
	}
	if x.Limit != 0 {
		says.Limit = int(math.Ceil(x.Limit.Seconds())) // To the holder 0 is no limit.
	}
	return says, nil
}

// repository is one that has the commit of a copy, and that no agent can write: for a check
// no folder is laid out.
func (r *Runs) repository(x run) (string, error) {
	if x.Check {
		return x.Project, nil
	}
	path, err := r.path(x)
	if err != nil {
		return "", err
	}
	return r.folders.Kept(x.Project, path, x.Commit, r.box.Words(x.Project, path))
}

// serve gives places to all copies that wait: when another comes, and with each Beat.
func (r *Runs) serve() {
	here := map[number.N]waiting{}
	for {
		select {
		case w := <-r.waits:
			here[w.n] = w
		case <-time.After(places.Beat):
		}
		if len(here) > 0 {
			r.round(here)
		}
	}
}

// round asks once who of the copies that wait gets a place, and records each place as it
// is given. Whoever need not wait any longer leaves here. What the others wait for is
// recorded at the end, in one act: it often changes for all of them at once.
func (r *Runs) round(here map[number.N]waiting) {
	var copies []places.Copy
	says, percent := map[number.N]string{}, 0 // why each of them waits, as it is recorded
	r.act(func(a *storage.Act) {
		percent = r.Free(a).Percent
		for _, x := range open.All(a) {
			if x.How != OnCopy {
				continue
			}
			from, _ := named.Get(a, x.Folder)
			long := x.Lasts > places.Patience || x.Lasts == 0 && x.Limit != 0
			c := places.Copy{N: x.N, Project: x.Project, Agent: from.Name, Need: places.Need{Check: x.Check, Long: long && !x.Check, Away: x.Limit != 0},
				Stopped: x.Stopped, Place: x.Place, Begun: x.Since}
			if w, ok := here[x.N]; ok { // Any other that waits is on its way here, or to its end.
				c.On, c.Since = w.on, w.since
			}
			copies, says[x.N] = append(copies, c), x.State.Why
		}
	})
	changed := map[number.N]string{}
	r.places.Round(copies, percent, func(c places.Copy, why string) {
		if c.Place != "" {
			r.record(c.N, func(x *run) { x.Place = c.Place })
		}
		if c.Stopped || c.Place != "" {
			close(here[c.N].over)
			delete(here, c.N)
		} else if says[c.N] != why {
			changed[c.N] = why
		}
	})
	if len(changed) == 0 {
		return
	}
	r.act(func(a *storage.Act) {
		for n, why := range changed {
			x, _ := all.Get(a, n)
			x.State.Why = why
			all.Put(a, n, x)
		}
	})
}

// begin has the place begin the run. What Git says against its folder, or
// a project.json with a fault, ends it, because it would be so each time.
func (r *Runs) begin(x run, place places.Place) error {
	job := holder.Job{N: x.N, Project: x.Project, Command: x.Command}
	if x.How == InIt {
		path, err := r.path(x)
		if err != nil {
			r.end(x.N, err.Error())
			return nil
		}
		folders.Forward(x.Project, path, r.box.Words(x.Project, path))
		job.Folder = path
	} else {
		from, err := r.repository(x)
		if err != nil {
			r.end(x.N, err.Error())
			return nil
		}
		if err := place.Bring(x.Project, from, x.Commit); err != nil {
			return err
		}
		job.Repository, job.Commit = place.Repository, x.Commit
		says, err := r.settings(x, from)
		if err != nil {
			r.end(x.N, err.Error())
			return nil
		}
		job.Prepare, job.Limit = says.Prepare, says.Limit
		if own := place.Own(x.Project); own != nil {
			// Never recorded: the run may begin anew on a machine without a box.
			job.Box = r.box.Words(x.Project, own...)
		}
	}
	// Follow goes on behind what is in the file, and that may be of an earlier try.
	if err := os.Remove(r.output(x.N)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if x.How == OnCopy { // The holder ends a long run that is still there, and that is not to count as its end.
		r.act(func(a *storage.Act) {
			for _, other := range open.All(a) {
				if other.Place == x.Place && other.N != x.N {
					other.waitAnew()
					all.Put(a, other.N, other)
				}
			}
		})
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
func (r *Runs) lost(x run, place places.Place) error {
	if x.How == OnCopy {
		r.record(x.N, (*run).waitAnew)
		return nil
	}
	if err := holder.WaitTurn(place.Socket, x.N); err != nil {
		return err
	}
	r.end(x.N, "broken off")
	return nil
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
// it was read. Every end comes through here, and is told in the same act. A bad one
// that was stopped says only that: "exit 137" would look like a lack of memory.
func (r *Runs) record(n number.N, change func(x *run)) {
	r.act(func(a *storage.Act) {
		x, _ := all.Get(a, n)
		change(&x)
		if x.Stopped && x.State.Is == number.Bad {
			x.State.Why = "stopped"
		}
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
