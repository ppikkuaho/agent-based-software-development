// Package places knows which machines there are and where on them something can
// run. This file has the machine that the program itself runs on, `here`; pool.go
// has the others, and room_darwin.go how full this Mac is.
package places

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"core/machines/internal/holder"
)

// Place is where something can run. Its ID is that of one holder: the next one
// in the same place has another, because it knows nothing of the runs before.
type Place struct {
	ID, Machine, Socket string
	Repository          string  // on that machine, with the commit that Bring was last called for
	folder              string  // what our places on that machine share
	free                float64 // GB of disk there
}

// Places are all places, for turns and for copies.
type Places struct {
	folder   string // all in it can be made again
	machines map[string]machine
	order    []string // the names of the machines, as they are asked for a place
	starting sync.Mutex
}

// machine is what the setting says of a machine, for copies.
type machine struct {
	Places, Processors int
	For                string // tests: no check runs there; empty: all do
}

const tests = "tests"

// Need is what a copy needs of a machine.
type Need struct {
	On    string // the kind of machine, "linux" or "mac", or any if it is empty
	Check bool
	Long  bool // it has a limit of its own: it never runs here, and leaves checks a place
}

const (
	here  = "here"
	turns = "turns" // the place for turns; those for copies are 1, 2, ...

	now      = 2 * time.Second // for an answer when somebody only looks who is there
	patience = time.Minute     // after that a place is gone

	idle  = "1800" // seconds without a run, after which a holder ends
	least = 11     // GB free where a copy begins: 10 stay free on every machine, and a run writes some
)

// ours is the full name of a place. A version of this program with another holder
// has places of its own, and the runs in those from before go on there.
func ours(name string) string {
	return fmt.Sprintf("%s-%.4x", name, sha256.Sum256(holder.Program))
}

// kind says what kind of machine it is. Those of the pool all have Linux.
func kind(machine string) string {
	if machine == here && runtime.GOOS == "darwin" {
		return "mac"
	}
	return "linux"
}

// Serves says whether a copy with this need can run on the machine.
func (p *Places) Serves(machine string, need Need) bool {
	return (need.On == "" || need.On == kind(machine)) && !(need.Check && p.machines[machine].For == tests) &&
		!(need.Long && machine == here)
}

// New reads the setting machines.json in folder, which is the part's own. Machines are
// asked in the order in which they stand there, but `here` last: it serves only when
// no other has a place.
func New(folder string) (*Places, error) {
	p := &Places{folder: filepath.Join(folder, "cache"), machines: map[string]machine{
		// Not the laptop: whether a check of ours ends there in time has never been measured.
		"srv1": {Places: 2, Processors: 2},
		here:   {Places: 3, Processors: 2},
	}, order: []string{"srv1", here}}
	measure()
	setting := filepath.Join(folder, "machines.json")
	text, err := os.ReadFile(setting)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	p.machines = nil // Otherwise these would stay beside what the file names.
	if err := json.Unmarshal(text, &p.machines); err != nil {
		return nil, fmt.Errorf("%s: %w", setting, err)
	}
	for name, machine := range p.machines {
		if machine.For != "" && machine.For != tests {
			return nil, fmt.Errorf(`%s: "for" of %s is %q, not %q`, setting, name, machine.For, tests)
		}
	}
	p.order = keys(text)
	if i := slices.Index(p.order, here); i >= 0 {
		p.order = append(slices.Delete(p.order, i, i+1), here)
	}
	return p, nil
}

// keys gives the keys of an object in the order of the text, which a map does not
// keep. The text has been read without a fault before.
func keys(object []byte) (names []string) {
	words := json.NewDecoder(bytes.NewReader(object))
	words.Token() // {
	for words.More() {
		name, _ := words.Token()
		names = append(names, name.(string))
		var value json.RawMessage
		words.Decode(&value)
	}
	return names
}

// Here is the place for turns, always the same one, for any number of them, however
// little disk is free: without a turn no agent could make room.
func (p *Places) Here() (Place, error) { return p.hold(ours(turns), 0) }

// Free gives a place where a copy with this need can begin now. percent of this Mac
// is to stay free, and the places with the IDs in taken are given away, true to a
// long run. A long run gets one that a check can use only if another such place answers
// that no long run has: a check never waits for the end of a long one. If there is
// none, its ID is empty, and why says what is in the way, or nothing if all are taken.
// Whichever machine is asked before the one that gives the place, and lacks one, is asked
// for one more, unless its disk is nearly full; if none gives a place, that is all of them.
func (p *Places) Free(need Need, percent int, taken map[string]bool) (found Place, why string) {
	// Not one that is given away, also when it is gone: a new one in the same place
	// would empty the log that says why.
	given, used, needs := map[string]bool{}, 0, p.machines[here].Processors
	for id := range taken {
		given[path.Dir(id)] = true
		if strings.HasPrefix(id, here+"/") {
			used += needs
		}
	}
	ready, more := false, map[string]string{} // whether any has room on its disk; the name of the next on each machine
	var reasons, silent []string
	var spare Place // for a long run, once forChecks is more than one
	forChecks := 0  // the places that a check can use and no long run has
asking:
	for _, machine := range p.order {
		if !p.Serves(machine, need) {
			continue
		}
		free := -1.0 // until one answers
		for i := 1; i <= p.machines[machine].Places; i++ {
			name := ours(strconv.Itoa(i))
			place, err := p.at(machine, name, now)
			if err != nil {
				if more[machine] == "" && !given[machine+"/"+name] {
					more[machine] = name
				}
				continue
			}
			if free = place.free; free < least {
				continue
			}
			ready = true
			long, isTaken := taken[place.ID]
			if need.Long && p.machines[machine].For != tests {
				if !long {
					forChecks++
				}
				if !isTaken && spare.ID == "" {
					spare = place
				}
				if spare.ID != "" && forChecks > 1 {
					found = spare
					break asking
				}
				continue
			}
			if isTaken {
				continue
			}
			if machine == here {
				why = full(percent, used, needs)
			}
			if why == "" {
				found = place
				break asking
			}
		}
		if free < 0 {
			silent = append(silent, machine)
		} else if free < least {
			delete(more, machine)
			reasons = append(reasons, fmt.Sprintf("%s has %d GB free", machine, int(free)))
		}
	}
	for _, machine := range p.order {
		if machine == found.Machine {
			break
		}
		name, lacks := more[machine]
		if !lacks {
			continue
		}
		var err error
		if processors := p.machines[machine].Processors; machine == here {
			_, err = p.hold(name, processors)
		} else {
			err = p.request(machine, name, processors)
		}
		if err != nil {
			log.Printf("one more place on %s: %v", machine, err)
		}
	}
	if ready {
		return found, why
	}
	if last := len(silent) - 1; last > 0 {
		reasons = append(reasons, strings.Join(silent[:last], ", ")+" and "+silent[last]+" do not answer")
	} else if last == 0 {
		reasons = append(reasons, silent[0]+" does not answer")
	}
	if len(reasons) == 0 {
		return Place{}, "no machine is of that kind"
	}
	return Place{}, strings.Join(reasons, ", ")
}

// Find gives the place with this ID, and whether it is there. If not, usedUp says
// whether it is gone because it used more memory than it had. If one of the pool does
// not answer, Find waits for it, up to a minute, unless the pool has cleared it away.
func (p *Places) Find(id string) (place Place, there, usedUp bool) {
	parts := strings.Split(id, "/") // machine, name, token
	if len(parts) != 3 {
		return Place{}, false, false
	}
	for gone := time.Now().Add(patience); ; time.Sleep(time.Second) {
		place, err := p.at(parts[0], parts[1], patience)
		if err == nil || parts[0] == here || p.says(id, removed) || time.Now().After(gone) {
			there = err == nil && place.ID == id
			return place, there, !there && p.says(id, overMemory)
		}
	}
}

// Bring sees to it that the place has the commit of the project, which is in the
// repository from, and sets Repository to where. Here that is from itself.
func (p *Place) Bring(project, from, commit string) error {
	if p.Machine != here {
		return p.push(project, from, commit)
	}
	p.Repository = from
	return nil
}

// at gives the place with this name on the machine, if its holder answers within
// that time. If one of the pool does not, it is connected for the next time.
func (p *Places) at(machine, name string, within time.Duration) (Place, error) {
	place := Place{Machine: machine, Socket: filepath.Join(p.folder, machine, name+".sock")}
	if machine != here {
		var err error
		if place.folder, err = p.given(machine, name); err != nil {
			return Place{}, err
		}
	}
	token, free, err := holder.Who(place.Socket, within)
	if err != nil && machine != here {
		return Place{}, errors.Join(err, p.connect(place, name))
	}
	place.ID, place.free = machine+"/"+name+"/"+token, free
	return place, err
}

// hold gives the place with this name here, and starts its holder if none answers.
func (p *Places) hold(name string, processors int) (Place, error) {
	p.starting.Lock()
	defer p.starting.Unlock()
	if place, err := p.at(here, name, patience); err == nil {
		return place, nil
	}
	folder := filepath.Join(p.folder, here)
	if err := os.MkdirAll(folder, 0700); err != nil {
		return Place{}, err
	}
	// Each place has a program of its own, so that a new version does not change
	// the one of a holder that is at work.
	program := filepath.Join(folder, name+".py")
	if err := os.WriteFile(program, holder.Program, 0600); err != nil {
		return Place{}, err
	}
	words, err := os.Create(filepath.Join(folder, name+".log"))
	if err != nil {
		return Place{}, err
	}
	defer words.Close()
	cmd := exec.Command("python3", program, folder, name, strconv.Itoa(processors), idle)
	cmd.Dir, cmd.Stdout, cmd.Stderr = folder, words, words
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // It goes on when this program ends.
	if err := cmd.Start(); err != nil {
		return Place{}, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for {
		if place, err := p.at(here, name, patience); err == nil {
			return place, nil
		}
		select {
		case err := <-ended:
			return Place{}, fmt.Errorf("the holder ended at once, see %s: %w", words.Name(), err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}
