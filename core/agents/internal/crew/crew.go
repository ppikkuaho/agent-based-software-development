// Package crew knows who there is, what each has not heard yet, when a turn
// begins and what follows its end.
package crew

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"core/agents/internal/turn"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

// Report is how an agent stands: its role, at work or at rest, since when, and
// how its last turn ended.
type Report struct {
	Project string
	Role    string // the role with which the agent was started, for example "coordinator" or "builder"
	AtWork  bool
	Waiting bool // a message is there that the agent has not heard yet
	Since   time.Time
	Ended   string
	Folder  machines.Folder
}

type agent struct {
	Name, Project, Role string
	Model, Effort       string // as it began: with another one it would read its whole conversation anew
	Folder              machines.Folder
	Run                 number.N // its turn; 0 at rest
	Since               time.Time
	Said                string    // at the end of its last turn
	Waiting             []message // what it had not heard when its last turn ended, and all that came since
	Due                 bool      // at rest, and a turn has to begin
	Again               bool      // this turn was begun because the one before broke off
}

type message struct {
	N    number.N
	Text string
}

var agents = storage.Of[agent]("agents", "agent")

// Crew is the door of Agents; what its operations do is described there. They
// only record and have the loop look again.
type Crew struct {
	store     *storage.Store
	machines  machines.Door
	documents documents.Door
	house     housekeeping.Door
	turns     turn.Turns
	rested    func(a *storage.Act, agent string)

	looking sync.Mutex  // the loop is one: a message is put by nobody else meanwhile
	later   *time.Timer // the next look in a pause
}

func New(s *storage.Store, m machines.Door, d documents.Door, h housekeeping.Door, env []string,
	rested func(a *storage.Act, agent string)) *Crew {
	return &Crew{store: s, machines: m, documents: d, house: h, turns: turn.New(s.Folder("agents"), env), rested: rested}
}

func (c *Crew) Tell(a *storage.Act, project, who, text string) string {
	to, there := agents.Get(a, who)
	if !there {
		role, ok := c.documents.Read(a, project, "role "+who, 0)
		if !ok {
			return ""
		}
		if turn.One(who) {
			to, there = one(a, project, who)
		}
		if !there {
			to = agent{Name: fmt.Sprintf("%s-%d", who, a.Number()), Project: project, Role: who, Since: time.Now()}
			to.Folder = c.machines.Folder(a, project, to.Name, "")
			text = role.Text + "\n\n" + text
		}
	}
	to.Waiting = append(to.Waiting, message{a.Number(), text})
	to.Due = to.Run == 0
	agents.Put(a, to.Name, to)
	a.After(c.look)
	return to.Name
}

// one gives the agent of a role of which a project has one, if it is there yet.
func one(a *storage.Act, project, role string) (agent, bool) {
	all := agents.All(a)
	i := slices.IndexFunc(all, func(x agent) bool { return x.Project == project && x.Role == role })
	if i < 0 {
		return agent{}, false
	}
	return all[i], true
}

func (c *Crew) Look(a *storage.Act, name string) (Report, bool) {
	x, ok := agents.Get(a, name)
	return Report{Project: x.Project, Role: x.Role, AtWork: x.Run != 0, Waiting: len(c.unheard(x)) > 0,
		Since: x.Since, Ended: x.Said, Folder: x.Folder}, ok
}

func (c *Crew) unheard(x agent) []message {
	return slices.DeleteFunc(x.Waiting, func(m message) bool { return c.turns.Heard(x.Name, m.N) })
}

func (c *Crew) Talk(a *storage.Act, project, role string) (attach []string, ok bool) {
	panic("not built yet: agents.Talk")
}

func (c *Crew) Changed(a *storage.Act, n number.N) {
	for _, x := range agents.All(a) {
		if x.Run == n && n != 0 {
			c.follow(a, x)
			return
		}
	}
}

func (c *Crew) Start(a *storage.Act) {
	for _, x := range agents.All(a) {
		c.Changed(a, x.Run) // looks at the record anew: rested may have told x something
	}
	a.After(c.look)
}

// follow records what follows the end of a turn, if it has ended. A turn that
// broke off is begun again; not if it was begun for that reason and broke within
// a minute, or one that cannot start would be begun for ever.
func (c *Crew) follow(a *storage.Act, x agent) {
	run, _ := c.machines.Look(a, x.Run)
	if run.Is == number.Open {
		return
	}
	broke := run.Is == number.Bad
	x.Run, x.Since, x.Said = 0, time.Now(), strings.TrimSpace(run.Output)
	if x.Said == "" {
		x.Said = run.Why
	}
	x.Waiting = c.unheard(x)
	x.Again = broke && !(x.Again && run.Used.Took < time.Minute) // the time it ran, not the time it waited for a machine
	x.Due = x.Again || !broke && len(x.Waiting) > 0
	agents.Put(a, x.Name, x)
	if x.Due {
		a.After(c.look)
		return
	}
	c.rested(a, x.Name) // the last step, because it may tell x something
}

// look is one round of the loop. Each act that leaves something to do has it run
// once more.
func (c *Crew) look() {
	c.looking.Lock()
	defer c.looking.Unlock()
	if c.later != nil {
		c.later.Stop()
	}
	if c.begin(c.bring()) {
		c.later = time.AfterFunc(time.Second, c.look)
	}
}

// bring puts every message that waits into its inbox, and says which those are.
func (c *Crew) bring() map[number.N]bool {
	var all []agent
	c.store.Act(func(a *storage.Act) error { all = agents.All(a); return nil })
	there := map[number.N]bool{}
	for _, x := range all {
		for _, m := range x.Waiting {
			c.turns.Put(x.Name, m.N, m.Text)
			there[m.N] = true
		}
	}
	return there
}

// begin begins a turn for everyone who is due and whose messages are there. If
// somebody has to wait for the end of a pause, it says so.
func (c *Crew) begin(there map[number.N]bool) (paused bool) {
	c.store.Act(func(a *storage.Act) error {
		for _, x := range agents.All(a) {
			if !x.Due || slices.ContainsFunc(x.Waiting, func(m message) bool { return !there[m.N] }) {
				continue // a message that is not there came a moment ago, and its Tell has the loop look again
			}
			if c.house.Paused(a) {
				paused = true
				return nil
			}
			role := c.turns.Role(x.Role)
			if x.Model == "" {
				x.Model, x.Effort = role.Model, role.Effort
			}
			role.Model, role.Effort = x.Model, x.Effort
			x.Run = c.machines.Run(a, x.Folder, c.turns.Command(x.Name, role), machines.InIt)
			x.Due, x.Since = false, time.Now()
			agents.Put(a, x.Name, x)
		}
		return nil
	})
	return paused
}
