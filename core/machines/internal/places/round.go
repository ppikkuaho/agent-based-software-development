package places

import (
	"fmt"
	"log"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"core/number"
)

// Need is what a copy needs of a machine.
type Need struct {
	On    string // the kind of machine, "linux" or "mac", or any if it is empty
	Check bool
	Long  bool // it has a limit of its own: it never runs here, and leaves checks a place
}

// Copy is one that waits for a place or has one.
type Copy struct {
	N number.N
	Need
	Since   time.Time // when it began to wait; zero: it cannot take a place yet, and none goes before it
	Stopped bool      // it needs no place any more
	Place   string    // the ID of the one it has; empty: it waits
	Begun   bool      // there
}

// Patience is how long a check waits before it takes the place of a long run: a place that
// has ended because it was idle is back sooner. Only a test sets it.
var Patience = 5 * time.Minute

const least = 11 // GB free where a copy begins: 10 stay free on every machine, and a run writes some

// Round goes once through the copies that wait, checks before all others, long runs last,
// and among each in the order given. It answers each with its place, or with why it has
// none, before it asks a machine for the next. percent of this Mac is to stay free.
//
// A long run gets a place that a check can use only if another such place answers that no
// long run has. A check that has waited for as long as Patience gets the place of a long
// run that has begun. Then both have it until the check begins, and it counts as the check's.
func (p *Places) Round(copies []Copy, percent int, answer func(c Copy, why string)) {
	var checks, ordinary, long []Copy
	has := map[string]Copy{} // by the ID of the place
	for _, c := range copies {
		switch {
		case c.Place != "":
			_, two := has[c.Place]
			c.Long = c.Long && !two
			has[c.Place] = c
		case c.Long:
			long = append(long, c)
		case c.Check:
			checks = append(checks, c)
		default:
			ordinary = append(ordinary, c)
		}
	}
	refused := map[Need]string{} // and why: whoever has the same need waits for the same
	for _, c := range slices.Concat(checks, ordinary, long) {
		if c.Since.IsZero() {
			return
		}
		if !c.Stopped && refused[c.Need] == "" {
			place, why := p.search(c.Need, percent, has)
			if place.ID == "" && c.Check && time.Since(c.Since) >= Patience {
				others := maps.Clone(has)
				maps.DeleteFunc(others, func(_ string, c Copy) bool { return c.Long && c.Begun })
				place, _ = p.search(c.Need, percent, others)
			}
			// One that has come only since another was refused is for that one, if it serves it.
			held := false
			for need := range refused {
				held = held || p.serves(place.Machine, need)
			}
			if place.ID != "" && !held {
				c.Place = place.ID
				has[c.Place] = c
			} else {
				refused[c.Need] = "waits for a place"
				if c.On != "" {
					refused[c.Need] += " on " + c.On
				}
				if why != "" {
					refused[c.Need] += ": " + why
				}
			}
		}
		answer(c, refused[c.Need])
	}
}

// serves says whether a copy with this need can run on the machine.
func (p *Places) serves(machine string, need Need) bool {
	return (need.On == "" || need.On == kind(machine)) && !(need.Check && p.machines[machine].For == tests) &&
		!(need.Long && machine == here)
}

// search gives a place where a copy with this need can begin now, beside those that have
// one. If there is none, its ID is empty, and why says what is in the way, or nothing if
// all are taken. Every machine that the search has gone through, and that lacks a place,
// is asked for one more, unless its disk is nearly full.
func (p *Places) search(need Need, percent int, has map[string]Copy) (found Place, why string) {
	// Not one that is given away, also when it is gone: a new one in the same place
	// would empty the log that says why.
	given, used, needs := map[string]bool{}, 0, p.machines[here].Processors
	for id := range has {
		given[path.Dir(id)] = true
		if strings.HasPrefix(id, here+"/") {
			used += needs
		}
	}
	ready := false // whether any has room on its disk
	var reasons, silent []string
	var spare Place // for a long run, once forChecks is more than one
	forChecks := 0  // the places that a check can use and no long run has
asking:
	for _, machine := range p.order {
		if !p.serves(machine, need) {
			continue
		}
		free, lacks := -1.0, "" // until one answers; the name of the next place
		for i := 1; i <= p.machines[machine].Places; i++ {
			name := ours(strconv.Itoa(i))
			place, err := p.at(machine, name, now)
			if err != nil {
				if lacks == "" && !given[machine+"/"+name] {
					lacks = name
				}
				continue
			}
			if free = place.free; free < least {
				continue
			}
			ready = true
			by, taken := has[place.ID]
			if need.Long && p.machines[machine].For != tests {
				if !by.Long {
					forChecks++
				}
				if !taken && spare.ID == "" {
					spare = place
				}
				if spare.ID != "" && forChecks > 1 {
					found = spare
					break asking
				}
				continue
			}
			if taken {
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
			reasons = append(reasons, fmt.Sprintf("%s has %d GB free", machine, int(free)))
			continue
		}
		if lacks == "" {
			continue
		}
		var err error
		if processors := p.machines[machine].Processors; machine == here {
			_, err = p.hold(lacks, processors)
		} else {
			err = p.request(machine, lacks, processors)
		}
		if err != nil {
			log.Printf("one more place on %s: %v", machine, err)
		}
	}
	if ready {
		if found.ID == "" && spare.ID != "" {
			why = "the last one is kept for checks"
		}
		return found, why
	}
	if last := len(silent) - 1; last > 0 {
		reasons = append(reasons, strings.Join(silent[:last], ", ")+" and "+silent[last]+" have no place ready yet")
	} else if last == 0 {
		reasons = append(reasons, silent[0]+" has no place ready yet")
	}
	if len(reasons) == 0 {
		return Place{}, "no machine is of that kind"
	}
	return Place{}, strings.Join(reasons, ", ")
}
