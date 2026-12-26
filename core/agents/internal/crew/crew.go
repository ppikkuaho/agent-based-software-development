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
	AtWork  bool
	Waiting bool // a message is there that the agent has not heard yet; one about a steering text or its role does not count
	Since   time.Time
	Ended   string
	Folder  machines.Folder
}

type agent struct {
	Name, Project, Role string
	Folder              machines.Folder
	Run                 number.N // its turn; 0 at rest
	Since               time.Time
	Said                string         // at the end of its last turn
	Waiting             []message      // what it had not heard when its last turn ended, and all that came since
	Due                 bool           // at rest, and a turn has to begin
	Again               bool           // this turn was begun because the one before broke off
	Front               string         // what begins its conversation, as long as it is not written; no turn begins before
	Files               []string       // written with it: the paths whose text belongs behind it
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
}

// Person is the name by which the other parts call the person.
const Person = "person"

func loud(m message) bool { return m.Quiet == "" }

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

func (c *Crew) Tell(a *storage.Act, project, by, who, text string) string {
	to, there := agents.Get(a, who)
	if !there {
		role, ok := c.role(a, project, who)
		if !ok {
			return ""
		}
		if turn.One(who) {
			to, there = one(a, project, who)
		}
		if !there {
			var order []string
			if !turn.One(who) { // else an order from days ago would stand in front for ever
				order, text = []string{text}, ""
			}
			to = c.fresh(a, project, who, role, order...)
		}
	}
	if text != "" {
		to.Waiting = append(to.Waiting, message{N: a.Number(), Text: text, Person: by == Person})
	}
	to.Due = to.Run == 0
	agents.Put(a, to.Name, to)
	a.After(c.look)
	return to.Name
}

// role gives what every agent of that role is told: the text of the role, and before
// its "## Files" the paragraph "every role". Its version grows with each
// edit of either. False: there is no such role.
func (c *Crew) role(a *storage.Act, project, name string) (documents.Text, bool) {
	role, ok := c.documents.Read(a, project, "role "+name, 0)
	if !ok {
		return documents.Text{}, false
	}
	every, _ := c.documents.Read(a, project, "every role", 0) // it comes with the program
	end := strings.Index(role.Text+"\n## Files\n", "\n## Files\n")
	role.Text = role.Text[:end] + "\n" + every.Text + role.Text[end:]
	role.Version += every.Version
	return role, true
}

// fresh is a new agent, whose conversation begins with the text of its role and, if it is
// there for one, the order.
func (c *Crew) fresh(a *storage.Act, project, role string, text documents.Text, order ...string) agent {
	x := agent{Name: fmt.Sprintf("%s-%d", role, a.Number()), Project: project, Role: role, Since: time.Now(), Told: mark(text.Text)}
	x.Folder = c.machines.Folder(a, project, x.Name, "")
	x.Known = c.front(a, &x, append([]string{text.Text}, order...)...)
	x.Known["role "+role] = text.Version
	return x
}

// anew has x's conversation begin with the texts as they are now, from its next
// summary on. Until then x works by the text of its role that it was told last, so it gets
// another one in a quiet message. If it has not heard the last such message, that one gets
// the newest text. Known stays: of the steering texts this tells x nothing.
func (c *Crew) anew(a *storage.Act, x *agent) {
	role, _ := c.role(a, x.Project, x.Role) // of a role with one agent the program has a text
	c.front(a, x, role.Text)
	before := x.Told
	x.Told = mark(role.Text)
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
	x.Waiting[i].Text = newRole + role.Text
}

// front puts together what begins x's conversation: the texts, behind them those of
// Documents that they name, and last the steering texts of x's role, whose versions it
// gives. Every other name is a path in Files.
func (c *Crew) front(a *storage.Act, x *agent, texts ...string) (versions map[string]int) {
	var names []string
	for _, text := range texts {
		names = append(names, named(text)...)
	}
	front, files := strings.Join(texts, "\n\n"), []string(nil)
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		if text, ok := c.documents.Read(a, x.Project, name, 0); ok {
			front += "\n\n<file path=\"" + name + "\">\n" + text.Text + "\n</file>"
		} else {
			files = append(files, name)
		}
	}
	versions = map[string]int{}
	for _, s := range c.turns.Role(x.Role).Steering {
		if text, ok := c.documents.Read(a, x.Project, s.Name, 0); ok {
			front += fmt.Sprintf("\n\n%s, version %d\n%s", s.Name, text.Version, text.Text)
			versions[s.Name] = text.Version
		}
	}
	x.Front, x.Files = front, files
	return versions
}

// EndOfMessage is the line that ends a message of core tell.
const EndOfMessage = "[End of message]"

// named gives the names below every "## Files" in a text, without a bullet or
// backticks. A section ends at an empty line after its first name, at the next
// heading, or where core tell ends a message.
func named(text string) (names []string) {
	inside, empty := false, false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "## "), line == EndOfMessage:
			inside, empty = line == "## Files", true
		case line == "":
			inside = inside && empty
		case inside:
			names, empty = append(names, strings.Trim(strings.TrimPrefix(line, "- "), "`")), false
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
	return Report{Project: x.Project, Role: x.Role, AtWork: x.Run != 0 || x.Due, Waiting: slices.ContainsFunc(c.unheard(x), loud),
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
		text, ok := c.role(a, project, role)
		if !ok {
			return nil, false
		}
		x = c.fresh(a, project, role, text)
		agents.Put(a, x.Name, x)
		a.After(c.look)
	}
	begin, attach := c.turns.Window(x.Name, c.turns.Role(role))
	c.machines.Run(a, x.Folder, begin, machines.InIt, 0)
	return attach, true
}

func (c *Crew) Changed(a *storage.Act, n number.N) {
	for _, x := range agents.All(a) {
		if x.Run == n {
			c.follow(a, x)
			return
		}
	}
}

func (c *Crew) Start(a *storage.Act) {
	for _, x := range agents.All(a) { // this version can have another text of the role
		if turn.One(x.Role) {
			c.anew(a, &x)
			agents.Put(a, x.Name, x)
		}
	}
	for _, x := range agents.All(a) {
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
		for _, x := range agents.All(a) {
			role := c.turns.Role(x.Role)
			if !role.One {
				continue
			}
			lasting = true
			own, _, _, _ := c.documents.Look(a, x.Project, "role "+x.Role)
			every, _, _, _ := c.documents.Look(a, x.Project, "every role")
			known := map[string]int{"role " + x.Role: own + every} // the version that role gives
			for _, s := range role.Steering {
				version, at, by, ok := c.documents.Look(a, x.Project, s.Name)
				if !ok {
					continue
				}
				known[s.Name] = version
				if version == x.Known[s.Name] || by == x.Name {
					continue
				}
				x.Waiting = c.unheard(x)
				if !slices.ContainsFunc(x.Waiting, func(m message) bool { return m.Quiet == s.Name }) {
					x.Waiting = append(x.Waiting, message{N: a.Number(), Text: fmt.Sprintf(notice, s.Called, at.Local().Format("15:04")), Quiet: s.Name})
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

// The owner has approved these words. Behind newRole stands the whole text.
const (
	notice  = "[Message from GUI 2, not from an agent or the user]\nThe %s was edited at %s. You have not read the latest version."
	newRole = "[Message from GUI 2, not from an agent or the user]\nThe text of your role has changed. From now on this one counts, in place of the one that you began with:\n"
)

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
			if loud(m) {
				c.turns.Put(x.Name, m.N, m.Text)
			} else {
				c.turns.PutQuiet(x.Name, m.N, m.Text)
			}
			there[m.N] = true
		}
	}
	return there
}

// begin begins a turn for everyone who is due and whose front and messages are there; in a
// pause only for whom the person waits. If somebody has to wait for its end, it says so.
func (c *Crew) begin(there map[number.N]bool) (paused bool) {
	c.store.Act(func(a *storage.Act) error {
		for _, x := range agents.All(a) {
			if !x.Due || x.Front != "" || slices.ContainsFunc(x.Waiting, func(m message) bool { return !there[m.N] }) {
				continue // what is not there was recorded a moment ago, and that has the loop look again
			}
			if c.house.Paused(a) && !c.personWaits(x) {
				paused = true
				continue
			}
			x.Run = c.machines.Run(a, x.Folder, c.turns.Command(x.Name, c.turns.Role(x.Role)), machines.InIt, 0)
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
	return c.turns.Role(x.Role).Window && slices.ContainsFunc(c.unheard(x), func(m message) bool { return m.Person })
}
