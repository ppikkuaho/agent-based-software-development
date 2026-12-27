package places

import (
	"cmp"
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
	Long  bool // it may last longer than Patience: it leaves checks a place. No check is long
	Away  bool // it never runs here
}

// Copy is one that waits for a place or has one.
type Copy struct {
	N              number.N
	Project, Agent string // whose it is
	Need
	Since   time.Time // when it began to wait; zero: it is not ready yet
	Stopped bool      // it needs no place any more
	Place   string    // the ID of the one it has; empty: it waits
	Begun   time.Time // there; zero: not yet
}

// Patience is how long a check waits before it takes the place of a long run: a place that
// has ended because it was idle is back sooner. Only a test sets it.
var Patience = 5 * time.Minute

const least = 11 // GB free where a copy begins: 10 stay free on every machine, and a run writes some

// Round goes once through the copies that wait, checks before all others, long runs last.
// Among each, the project with the fewest copies that have a place is next, then the order
// given. A copy not yet ready holds up those behind it unless it is stopped. A stopped
// copy gets an answer only if it is already waiting. Round answers each with its place,
// or with why it has none, before it asks a machine for the next. percent of this Mac
// is to stay free.
//
// A long run gets a place that a check can use only if another on the same kind of machine
// answers that no long run has, or if the setting has no other. A check that has waited for
// as long as Patience gets the place of a long run that has begun, also if one that is
// before it in turn is refused. Then both have it until the check begins, and it counts as
// the check's.
func (p *Places) Round(copies []Copy, percent int, answer func(c Copy, why string)) {
	var waiting []Copy
	has := map[string]Copy{}  // by the ID of the place
	under := map[string]int{} // how many copies of a project have a place
	for _, c := range copies {
		if c.Place == "" {
			waiting = append(waiting, c)
			continue
		}
		_, two := has[c.Place]
		c.Long = c.Long && !two
		has[c.Place] = c
		under[c.Project]++
	}
	type refusal struct {
		why  string
		late bool // it holds for those past Patience too, whom the place of a long run would do
	}
	refused := map[Need]refusal{} // the same for whoever has the same need
	for len(waiting) > 0 {
		c := slices.MinFunc(waiting, func(a, b Copy) int { // the first of those that are equal
			return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(under[a.Project], under[b.Project]))
		})
		waiting = slices.DeleteFunc(waiting, func(other Copy) bool { return other.N == c.N })
		if c.Stopped {
			if !c.Since.IsZero() {
				answer(c, "")
			}
			continue
		}
		if c.Since.IsZero() {
			return
		}
		late := c.Check && time.Since(c.Since) >= Patience
		if was, known := refused[c.Need]; !known || late && !was.late {
			place, why := Place{}, was.why
			if !known {
				place, why = p.search(c.Need, percent, has)
			}
			if place.ID == "" && late {
				others := maps.Clone(has)
				maps.DeleteFunc(others, func(_ string, c Copy) bool { return c.Long && !c.Begun.IsZero() })
				place, _ = p.search(c.Need, percent, others)
			}
			// One that is free only since another was refused is for that one, if it serves it.
			_, taken := has[place.ID]
			held := false
			for need := range refused {
				held = held || !taken && p.serves(place.Machine, need)
			}
			if place.ID != "" && !held {
				c.Place = place.ID
				has[c.Place] = c
				under[c.Project]++
			} else {
				refused[c.Need] = refusal{why, late}
			}
		}
		if c.Place == "" {
			answer(c, p.waits(c, refused[c.Need].why, copies))
		} else {
			answer(c, "")
		}
	}
}

// rank is lower for a copy that goes before others, whatever their projects are.
func (n Need) rank() int {
	switch {
	case n.Check:
		return 0
	case n.Long:
		return 2
	}
	return 1
}

// waits says what c waits for: why, which may be empty, and whom its agent can write to.
// That is the one of another project who has had a place that c could use the longest.
// Whoever waits for a check has nobody to write to.
func (p *Places) waits(c Copy, why string, copies []Copy) string {
	var first Copy
	for _, other := range copies {
		machine, _, _ := strings.Cut(other.Place, "/")
		if other.Project != c.Project && !other.Check && !other.Begun.IsZero() && p.serves(machine, c.Need) &&
			(first.N == 0 || other.Begun.Before(first.Begun)) {
			first = other
		}
	}
	text, before := "waits for a place", ": "
	if c.On != "" {
		text += " on " + c.On
	}
	if why != "" {
		text, before = text+before+why, ", "
	}
	if first.N != 0 { // No duration: each change of the words is recorded.
		project := strings.TrimSuffix(path.Base(first.Project), ".git")
		text += fmt.Sprintf("%s%s of the project %s has had one since %s", before, first.Agent, project, first.Begun.Local().Format("15:04"))
	}
	return text
}

// serves says whether a copy with this need can run on the machine.
func (p *Places) serves(machine string, need Need) bool {
	return (need.On == "" || need.On == kind(machine)) && !(need.Check && p.machines[machine].For == tests) &&
		!(need.Away && machine == here)
}

// keeps says whether a long run leaves a place on this kind of machine for checks: only
// if the setting has more than one there that both could have, or it would wait for ever.
func (p *Places) keeps(on string, need Need) bool {
	both := 0
	for name, machine := range p.machines {
		if kind(name) == on && p.serves(name, need) && machine.For != tests {
			both += machine.Places
		}
	}
	return both > 1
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
	// By the kind of machine: a place for a long run, once forChecks is more than one, and
	// how many there are that a check can use and no long run has.
	spare, forChecks := map[string]Place{}, map[string]int{}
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
			if machine == here && !taken {
				if why = Full(percent, used, needs); why != "" {
					continue
				}
			}
			if on := kind(machine); need.Long && p.machines[machine].For != tests && p.keeps(on, need) {
				if !by.Long {
					forChecks[on]++
				}
				if _, one := spare[on]; !one && !taken {
					spare[on] = place
				}
				if one, ok := spare[on]; ok && forChecks[on] > 1 {
					found = one
					break asking
				}
				continue
			}
			if !taken {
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
		if found.ID == "" && len(spare) > 0 {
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
