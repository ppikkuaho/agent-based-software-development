// Package crew knows who there is, what each has not heard yet, when a turn
// begins and what follows its end.
package crew

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"core/agents/internal/beginning"
	"core/agents/internal/turn"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/storage"
)

// Report is how an agent stands: its role, at work or at rest, since when, and
// how its last turn ended. At work, it has a turn or is about to have one.
type Report struct {
	Project string
	Role    string // the role with which the agent was started
	Effort  turn.Effort
	AtWork  bool
	Waiting bool // a message is there that the agent has not heard yet; one about a steering text or its role does not count
	Since   time.Time
	Ended   string
	Folder  machines.Folder
}

type agent struct {
	Name, Project, Role string
	Effort              turn.Effort
	Folder              machines.Folder
	Run                 number.N // its turn; 0 at rest
	Since               time.Time
	Generation          string         // the conversation to which Said belongs
	Said                string         // at the end of its last turn
	Waiting             []message      // what it had not heard when its last turn ended, and all that came since
	Due                 bool           // at rest, and a turn has to begin
	Again               bool           // this turn was begun because the one before broke off
	Front               string         // what begins its conversation, as long as it is not written; no turn begins before
	Files               []string       // written with it: the paths whose text belongs behind it
	Index               turn.Index     // names supplied by this front alone
	Known               map[string]int // of the steering texts and that of its role, the version it began with or was last told of
	Told                string         // the mark of the text of its role that Known means; "": from a version that kept none
}

// mark tells one text of a role from another where the version cannot: all that come
// with the program are version 0.
func mark(role string) string { return fmt.Sprintf("%.8x", sha256.Sum256([]byte(role))) }

type message struct {
	N      number.N
	Text   string
	Quiet  string // the text of Documents it is about; it begins no turn. "": an ordinary message
	Person bool   // the person says it

	Files []string // paths that come with the first order of a lasting agent
	Index turn.Index
}

// Person is the name by which the other parts call the person.
const Person = "person"

func loud(m message) bool { return m.Quiet == "" }

var (
	agents = storage.Of[agent]("agents", "agent")
	// active are those with whom something can still happen by itself, and every one that a
	// project has one of, because it hears of edits and is looked up by its role.
	active = agents.Where(func(x agent) bool {
		return turn.One(x.Role) || x.Run != 0 || len(x.Waiting) > 0 || x.Front != "" || x.Due
	})
)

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

func (c *Crew) Tell(a *storage.Act, project, by, who, text string, effort turn.Effort) string {
	if !c.Knows(a, project, who) {
		return ""
	}
	to, there := agents.Get(a, who)
	if !there && turn.One(who) {
		to, there = one(a, project, who)
	}
	var files []string
	var index turn.Index
	if !there {
		var order []string
		if !turn.One(who) { // else an order from days ago would stand in front for ever
			order, text = []string{text}, ""
		}
		begins := beginning.Of(a, c.documents, project, who, order...)
		to = c.fresh(a, project, who, begins)
		to.Effort = effort.For(who)
		if text != "" {
			text, files, index = beginning.WithFiles(a, c.documents, project, text)
		}
	}
	if text != "" {
		to.Waiting = append(to.Waiting, message{N: a.Number(), Text: text, Files: files, Index: index, Person: by == Person})
	}
	to.Due = to.Run == 0
	agents.Put(a, to.Name, to)
	a.After(c.look)
	return to.Name
}

func (c *Crew) Knows(a *storage.Act, project, who string) bool {
	_, ok := agents.Get(a, who)
	return ok || beginning.IsRole(a, c.documents, project, who)
}

// fresh is a new agent, whose conversation begins with the text of its role and, if it is
// there for one, the order.
func (c *Crew) fresh(a *storage.Act, project, role string, begins beginning.Beginning) agent {
	x := agent{Name: fmt.Sprintf("%s-%d", role, a.Number()), Project: project, Role: role, Since: time.Now(),
		Index:      begins.Index,
		Generation: turn.RoleOf(role).Generation, Front: begins.Front, Files: begins.Files, Known: begins.Known, Told: mark(begins.Role)}
	x.Folder = c.machines.Folder(a, project, x.Name, "")
	return x
}

// anew has x's conversation begin with the texts as they are now, from its next
// summary on. Until then x works by the text of its role that it was told last, so it gets
// another one in a quiet message. If it has not heard the last such message, that one gets
// the newest text. Known stays: of the steering texts this tells x nothing.
func (c *Crew) anew(a *storage.Act, x *agent) {
	begins := beginning.Of(a, c.documents, x.Project, x.Role)
	x.Front, x.Files, x.Index = begins.Front, begins.Files, begins.Index
	before := x.Told
	x.Told = mark(begins.Role)
	if before == "" || before == x.Told {
		return
	}
	about := "role " + x.Role
	x.Waiting = c.unheard(*x)
	i := slices.IndexFunc(x.Waiting, func(m message) bool { return m.Quiet == about })
	if i < 0 {
		i = len(x.Waiting)
		x.Waiting = append(x.Waiting, message{N: a.Number(), Quiet: about})
	}
	x.Waiting[i].Text = begins.NewRole()
}

// one gives the agent of a role of which a project has one, if it is there yet.
func one(a *storage.Act, project, role string) (agent, bool) {
	all := active.All(a)
	i := slices.IndexFunc(all, func(x agent) bool { return x.Project == project && x.Role == role })
	if i < 0 {
		return agent{}, false
	}
	return all[i], true
}

func (c *Crew) Look(a *storage.Act, name string) (Report, bool) {
	x, ok := agents.Get(a, name)
	return Report{Project: x.Project, Role: x.Role, AtWork: x.Run != 0 || x.Due, Waiting: slices.ContainsFunc(c.unheard(x), loud),
		Effort: x.Effort.For(x.Role), Since: x.Since, Ended: x.Said, Folder: x.Folder}, ok
}

func (c *Crew) unheard(x agent) []message {
	return slices.DeleteFunc(x.Waiting, func(m message) bool { return c.turns.Heard(x.Name, m.N) })
}

func (c *Crew) Talk(a *storage.Act, project, role string) (attach []string, ok bool) {
	if !turn.RoleOf(role).Window {
		return nil, false
	}
	x, there := one(a, project, role)
	if !there {
		x = c.fresh(a, project, role, beginning.Of(a, c.documents, project, role))
		agents.Put(a, x.Name, x)
		a.After(c.look)
	}
	begin, attach := c.turns.Window(x.Name, turn.RoleOf(role), c.box(a, x))
	c.machines.Run(a, x.Folder, begin, machines.InIt, 0)
	return attach, true
}

// box has the words that go before each command of x.
func (c *Crew) box(a *storage.Act, x agent) []string {
	return c.machines.Box(a, x.Folder, c.turns.Own(x.Name, x.Generation))
}

func (c *Crew) Changed(a *storage.Act, n number.N) {
	for _, x := range active.All(a) {
		if x.Run == n {
			c.follow(a, x)
			return
		}
	}
}

func (c *Crew) Start(a *storage.Act) {
	for _, x := range active.All(a) { // this version can have another text of the role
		if turn.One(x.Role) {
			if generation := turn.RoleOf(x.Role).Generation; x.Generation != generation {
				x.Generation, x.Said = generation, "" // a later reminder can put the last answer in an order
			}
			c.anew(a, &x)
			agents.Put(a, x.Name, x)
		}
	}
	for _, x := range active.All(a) {
		if x.Run != 0 {
			c.Changed(a, x.Run) // looks at the record anew: rested may have told x something
		}
	}
	a.After(c.look)
	a.After(c.login)
}

// login tells the person once a minute of each login that is gone.
func (c *Crew) login() {
	for _, words := range c.turns.LoginsGone() {
		c.house.Alarm(words)
	}
	time.AfterFunc(time.Minute, c.login)
}

// follow records what follows the end of a turn, if it has ended. A turn that
// broke off is begun again; not if it was begun for that reason, or one that
// breaks off each time would be begun for ever.
func (c *Crew) follow(a *storage.Act, x agent) {
	if status, _ := c.machines.Status(a, x.Run); status.Is == number.Open {
		return
	}
	run, _ := c.machines.Look(a, x.Run)
	broke := run.Is == number.Bad
	x.Run, x.Since, x.Said = 0, time.Now(), strings.TrimSpace(run.Output)
	if x.Said == "" {
		x.Said = run.Why
	}
	x.Waiting = c.unheard(x)
	x.Again = broke && !x.Again
	x.Due = x.Again || !broke && slices.ContainsFunc(x.Waiting, loud)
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
	lasting := c.steer()
	if c.begin(c.bring()) || lasting {
		c.later = time.AfterFunc(time.Second, c.look)
	}
}

// steer looks whether a steering text has a version that an agent whose role has the
// text does not know. The agent gets a quiet message, unless it wrote that version
// itself or has not heard the last one about the text. The same for the text of the role.
// It says whether there is an agent of a role with one agent: only those hear of edits.
func (c *Crew) steer() (lasting bool) {
	c.store.Act(func(a *storage.Act) error {
		for _, x := range active.All(a) {
			if !turn.One(x.Role) {
				continue
			}
			lasting = true
			known, edits := beginning.Newest(a, c.documents, x.Project, x.Role)
			for _, e := range edits {
				if known[e.Name] == x.Known[e.Name] || e.By == x.Name {
					continue
				}
				x.Waiting = c.unheard(x)
				if !slices.ContainsFunc(x.Waiting, func(m message) bool { return m.Quiet == e.Name }) {
					x.Waiting = append(x.Waiting, message{N: a.Number(), Text: e.Notice, Quiet: e.Name})
				}
			}
			if !maps.Equal(known, x.Known) {
				x.Known = known
				c.anew(a, &x)
				agents.Put(a, x.Name, x)
			}
		}
		return nil
	})
	return lasting
}

// bring writes every front that is recorded, puts every message that waits into
// its inbox, and says which those are.
func (c *Crew) bring() map[number.N]bool {
	var all []agent
	c.store.Act(func(a *storage.Act) error { all = active.All(a); return nil })
	there := map[number.N]bool{}
	for _, x := range all {
		if x.Front != "" {
			c.turns.Front(x.Name, x.Generation, x.Front, x.Files, x.Index)
			c.store.Act(func(a *storage.Act) error {
				// A newer one can have been recorded meanwhile. It stays for the next round.
				if now, _ := agents.Get(a, x.Name); now.Front == x.Front && slices.Equal(now.Files, x.Files) {
					now.Front, now.Files, now.Index = "", nil, nil
					agents.Put(a, x.Name, now)
				}
				return nil
			})
		}
		for _, m := range x.Waiting {
			if loud(m) {
				c.turns.Put(x.Name, m.N, m.Text, m.Files, m.Index)
			} else {
				c.turns.PutQuiet(x.Name, m.N, m.Text)
			}
			there[m.N] = true
		}
	}
	return there
}

// begin begins a turn for everyone who is due and whose front and messages are there; if the
// project is paused, only for whom the person waits. If somebody has to wait for the end of a pause, it says so.
func (c *Crew) begin(there map[number.N]bool) (paused bool) {
	c.store.Act(func(a *storage.Act) error {
		for _, x := range active.All(a) {
			if !x.Due || x.Front != "" || slices.ContainsFunc(x.Waiting, func(m message) bool { return !there[m.N] }) {
				continue // what is not there was recorded a moment ago, and that has the loop look again
			}
			if c.house.Paused(a, x.Project) && !c.personWaits(x) {
				paused = true
				continue
			}
			role := turn.RoleOf(x.Role)
			if x.Effort != "" {
				role.Effort = string(x.Effort)
			}
			x.Run = c.machines.Run(a, x.Folder, c.turns.Command(x.Name, role, c.box(a, x)), machines.InIt, 0)
			x.Due, x.Since = false, time.Now()
			agents.Put(a, x.Name, x)
		}
		return nil
	})
	return paused
}

// personWaits says whether the person can talk with x and has said something that x has
// not heard.
func (c *Crew) personWaits(x agent) bool {
	return turn.RoleOf(x.Role).Window && slices.ContainsFunc(c.unheard(x), func(m message) bool { return m.Person })
}
