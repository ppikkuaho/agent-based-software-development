// Package places knows which machines there are and where on them something can
// run. This file has the machine that the program itself runs on, `here`; pool.go
// has the others.
package places

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
	Repository          string // on that machine, of the project that Bring was last called for
	folder              string // what our places on that machine share
}

// Places are all places, for turns and for copies.
type Places struct {
	folder   string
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
)

// New reads the setting machines.json in folder, which is the part's own.
func New(folder string) (*Places, error) {
	p := &Places{folder: folder, machines: map[string]machine{"srv1": {Places: 2, Processors: 2}}}
	setting := filepath.Join(folder, "machines.json")
	text, err := os.ReadFile(setting)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	p.machines = nil // Otherwise srv1 would stay beside what the file names.
	if err := json.Unmarshal(text, &p.machines); err != nil {
		return nil, fmt.Errorf("%s: %w", setting, err)
	}
	return p, nil
}

// Here is the place for turns, always the same one, for any number of them.
func (p *Places) Here() (Place, error) { return p.hold(turns, 0) }

// Ready gives the places for copies that answer now.
func (p *Places) Ready() []Place {
	var ready []Place
	for machine, m := range p.machines {
		for i := 1; i <= m.Places; i++ {
			if place, err := p.at(machine, strconv.Itoa(i), now); err == nil {
				ready = append(ready, place)
			}
		}
	}
	return ready
}

// More says that somebody waits for a place for copies. If the setting allows one
// more, there will be one. A machine is asked for one at a time.
func (p *Places) More() {
	for machine, m := range p.machines {
		for i := 1; i <= m.Places; i++ {
			name := strconv.Itoa(i)
			if _, err := p.at(machine, name, now); err == nil {
				continue
			}
			var err error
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
// not answer, Find waits for it, up to a minute.
func (p *Places) Find(id string) (Place, bool) {
	parts := strings.Split(id, "/") // machine, name, token
	if len(parts) != 3 {
		return Place{}, false
	}
	for gone := time.Now().Add(patience); ; time.Sleep(time.Second) {
		place, err := p.at(parts[0], parts[1], patience)
		if err == nil || parts[0] == here || time.Now().After(gone) {
			return place, err == nil && place.ID == id
		}
	}
}

// Bring sees to it that the place has the commit of the project, and sets
// Repository to where. Here the project's own repository has it.
func (p *Place) Bring(project, commit string) error {
	if p.Machine != here {
		return p.push(project, commit)
	}
	p.Repository = project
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
	token, err := holder.Who(place.Socket, within)
	if err != nil && machine != here {
		return Place{}, errors.Join(err, p.connect(place, name))
	}
	place.ID = machine + "/" + name + "/" + token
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
	cmd := exec.Command("python3", program, folder, name, strconv.Itoa(processors), "0")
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
