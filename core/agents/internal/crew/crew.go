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
	Front               string    // what begins its conversation, as long as it is not written; no turn begins before
	Files               []string  // written with it: the paths whose text belongs behind it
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
			begins := []string{role.Text}
			if !turn.One(who) { // else an order from days ago would stand in front for ever
				begins, text = append(begins, text), ""
			}
			to = c.fresh(a, project, who, begins...)
		}
	}
	if text != "" {
		to.Waiting = append(to.Waiting, message{a.Number(), text})
	}
	to.Due = to.Run == 0
	agents.Put(a, to.Name, to)
	a.After(c.look)
	return to.Name
}

// fresh is a new agent, whose conversation begins with the texts.
func (c *Crew) fresh(a *storage.Act, project, role string, begins ...string) agent {
	x := agent{Name: fmt.Sprintf("%s-%d", role, a.Number()), Project: project, Role: role, Since: time.Now()}
	x.Folder = c.machines.Folder(a, project, x.Name, "")
	x.Front, x.Files = c.front(a, project, begins...)
	return x
}

// front puts together what begins a conversation: the texts, and behind them those
// of Documents that they name. Every other name is a path in files.
func (c *Crew) front(a *storage.Act, project string, texts ...string) (front string, files []string) {
	var names []string
	for _, text := range texts {
		names = append(names, named(text)...)
	}
	front = strings.Join(texts, "\n\n")
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		if text, ok := c.documents.Read(a, project, name, 0); ok {
			front += "\n\n<file path=\"" + name + "\">\n" + text.Text + "\n</file>"
		} else {
			files = append(files, name)
		}
	}
	return front, files
}

// named gives the names below "## Files" in a text. The section ends at an empty
// line after its first name, at the next heading, or where core tell ends a message.
func named(text string) (names []string) {
	inside := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case !inside:
			inside = line == "## Files"
		case line == "" && names == nil:
		case line == "", strings.HasPrefix(line, "## "), line == "[End of message]":
			return names
		default:
			names = append(names, line)
		}
	}
	return names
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
	if !c.turns.Role(role).Window {
		return nil, false
	}
	x, there := one(a, project, role)
	if !there {
		text, ok := c.documents.Read(a, project, "role "+role, 0)
		if !ok {
			return nil, false
		}
		x = c.fresh(a, project, role, text.Text)
		a.After(c.look)
	}
	begin, attach := c.turns.Window(x.Name, c.role(&x))
	agents.Put(a, x.Name, x)
	c.machines.Run(a, x.Folder, begin, machines.InIt)
	return attach, true
}

// role is what x runs with. Its model and effort are settled the first time.
func (c *Crew) role(x *agent) turn.Role {
	role := c.turns.Role(x.Role)
	if x.Model == "" {
		x.Model, x.Effort = role.Model, role.Effort
	}
	role.Model, role.Effort = x.Model, x.Effort
	return role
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
	for _, x := range agents.All(a) { // this version can have another text of the role
		if !turn.One(x.Role) || x.Front == "" && !c.turns.HasFront(x.Name) {
			continue
		}
		if role, ok := c.documents.Read(a, x.Project, "role "+x.Role, 0); ok {
			x.Front, x.Files = c.front(a, x.Project, role.Text)
			agents.Put(a, x.Name, x)
		}
	}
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

// bring writes every front that is recorded, puts every message that waits into
// its inbox, and says which those are.
func (c *Crew) bring() map[number.N]bool {
	var all []agent
	c.store.Act(func(a *storage.Act) error { all = agents.All(a); return nil })
	there := map[number.N]bool{}
	for _, x := range all {
		if x.Front != "" {
			c.turns.Front(x.Name, x.Front, x.Files)
			c.store.Act(func(a *storage.Act) error {
				// A newer one can have been recorded meanwhile. It stays for the next round.
				if now, _ := agents.Get(a, x.Name); now.Front == x.Front && slices.Equal(now.Files, x.Files) {
					now.Front, now.Files = "", nil
					agents.Put(a, x.Name, now)
				}
				return nil
			})
		}
		for _, m := range x.Waiting {
			c.turns.Put(x.Name, m.N, m.Text)
			there[m.N] = true
		}
	}
	return there
}

// begin begins a turn for everyone who is due and whose front and messages are there. If
// somebody has to wait for the end of a pause, it says so.
func (c *Crew) begin(there map[number.N]bool) (paused bool) {
	c.store.Act(func(a *storage.Act) error {
		for _, x := range agents.All(a) {
			if !x.Due || x.Front != "" || slices.ContainsFunc(x.Waiting, func(m message) bool { return !there[m.N] }) {
				continue // what is not there was recorded a moment ago, and that has the loop look again
			}
			if c.house.Paused(a) {
				paused = true
				return nil
			}
			x.Run = c.machines.Run(a, x.Folder, c.turns.Command(x.Name, c.role(&x)), machines.InIt)
			x.Due, x.Since = false, time.Now()
			agents.Put(a, x.Name, x)
		}
		return nil
	})
	return paused
}
