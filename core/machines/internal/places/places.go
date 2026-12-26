// Package places knows which machines there are and where on them something can
// run. This file has the machine that the program itself runs on, `here`; pool.go
// has the others, and room_darwin.go how full this Mac is.
package places

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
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
	Kind                string  // of the machine, "linux" or "mac"
	Repository          string  // on that machine, with the commit that Bring was last called for
	folder              string  // what our places on that machine share
	free                float64 // GB of disk there
}

// Places are all places, for turns and for copies.
type Places struct {
	folder   string // all in it can be made again
	machines map[string]machine
	starting sync.Mutex
}

// machine is what the setting says of a machine, for copies.
type machine struct{ Places, Processors int }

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

// of gives the machines of this kind, or all if it is empty, in the order of their
// names, but `here` last: it serves only when no other has a place.
func (p *Places) of(on string) []string {
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(p.machines)), func(machine string) bool { return on != "" && kind(machine) != on })
	if i := slices.Index(names, here); i >= 0 {
		names = append(slices.Delete(names, i, i+1), here)
	}
	return names
}

// New reads the setting machines.json in folder, which is the part's own.
func New(folder string) (*Places, error) {
	p := &Places{folder: filepath.Join(folder, "cache"), machines: map[string]machine{
		// Not the laptop: whether a check of ours ends there in time has never been measured.
		"srv1": {Places: 2, Processors: 2},
		here:   {Places: 3, Processors: 2},
	}}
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
	return p, nil
}

// Here is the place for turns, always the same one, for any number of them, however
// little disk is free: without a turn no agent could make room.
func (p *Places) Here() (Place, error) { return p.hold(ours(turns), 0) }

// Ready gives the places for copies that answer now and have room on their disk, on
// machines of the kind on, or of any if it is empty. If there is none, why says what
// is in the way on each machine.
func (p *Places) Ready(on string) (ready []Place, why string) {
	var reasons, silent []string
	for _, machine := range p.of(on) {
		answers, free := false, 0.0
		for i := 1; i <= p.machines[machine].Places; i++ {
			place, err := p.at(machine, ours(strconv.Itoa(i)), now)
			if err != nil {
				continue
			}
			answers, free = true, place.free
			if free >= least {
				ready = append(ready, place)
			}
		}
		if !answers {
			silent = append(silent, machine)
		} else if free < least {
			reasons = append(reasons, fmt.Sprintf("%s has %d GB free", machine, int(free)))
		}
	}
	if len(ready) > 0 {
		return ready, ""
	}
	if last := len(silent) - 1; last > 0 {
		reasons = append(reasons, strings.Join(silent[:last], ", ")+" and "+silent[last]+" do not answer")
	} else if last == 0 {
		reasons = append(reasons, silent[0]+" does not answer")
	}
	if len(reasons) == 0 && on != "" {
		return nil, "no machine is of that kind"
	}
	return nil, strings.Join(reasons, ", ")
}

// Last tells whether the place is on this Mac, which serves when no other machine does.
func (p Place) Last() bool { return p.Machine == here }

// Full says why no copy can begin in this place now, though it is there, if percent
// of this Mac is to stay free and the places with the IDs in taken are given away.
// Empty: it can. Only this Mac is ever full.
func (p *Places) Full(place Place, percent int, taken map[string]bool) string {
	if !place.Last() {
		return ""
	}
	needs, ours := p.machines[here].Processors, 0
	for id := range taken {
		if strings.HasPrefix(id, here+"/") {
			ours += needs
		}
	}
	return full(percent, ours, needs)
}

// More says that somebody waits for a place for copies, on a machine as in Ready. If the setting allows one
// more, there will be one. A machine is asked for one at a time, and for none while
// its disk is nearly full. The places with the IDs in taken are left alone, also
// when they are gone: a new one in the same place would empty the log that says why.
func (p *Places) More(on string, taken map[string]bool) {
	for _, machine := range p.of(on) {
		m := p.machines[machine]
		for i := 1; i <= m.Places; i++ {
			name := ours(strconv.Itoa(i))
			if slices.ContainsFunc(slices.Collect(maps.Keys(taken)), func(id string) bool { return path.Dir(id) == machine+"/"+name }) {
				continue
			}
			place, err := p.at(machine, name, now)
			if err == nil && place.free < least {
				break
			}
			if err == nil {
				continue
			}
			if machine == here {
				_, err = p.hold(name, m.Processors)
			} else {
				err = p.request(machine, name, m.Processors)
			}
			if err != nil {
				log.Printf("one more place on %s: %v", machine, err)
			}
			break
		}
	}
}

// Find gives the place with this ID; false once it is gone. If one of the pool does
// not answer, Find waits for it, up to a minute, unless the pool has cleared it away.
func (p *Places) Find(id string) (Place, bool) {
	parts := strings.Split(id, "/") // machine, name, token
	if len(parts) != 3 {
		return Place{}, false
	}
	for gone := time.Now().Add(patience); ; time.Sleep(time.Second) {
		place, err := p.at(parts[0], parts[1], patience)
		if err == nil || parts[0] == here || p.says(id, removed) || time.Now().After(gone) {
			return place, err == nil && place.ID == id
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
	place := Place{Machine: machine, Kind: kind(machine), Socket: filepath.Join(p.folder, machine, name+".sock")}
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
