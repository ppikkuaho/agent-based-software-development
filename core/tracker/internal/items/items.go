// Package items knows who has an item, who may move it, where its text lies, and
// who is told what.
package items

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"core/agents"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker/internal/waiting"
)

// After is what something waits for: numbers that all have to be good, and
// a Time that has to have come. Zero: no time.
type After struct {
	Numbers []number.N
	Time    time.Time
}

// Item is something that somebody owes: who has it, from whom, since when, and
// what it waits for.
type Item struct {
	N                         number.N
	Project, From, With, Text string
	After                     After
	State                     number.State
	Since                     time.Time

	// Opener is who opened it, also when others have passed it on since.
	Opener string
	Effort agents.Effort // last builder assignment, even after it has gone on

	// Waits: nobody has it yet, because it waits for After or for a place. With is
	// only who gets it afterwards, or done or dropped if it ends then.
	Waits bool

	// Waited has the numbers that the item has waited for since the last pass, also
	// once they are met.
	Waited []number.N

	// Wake is what the agent that has the item waits to be woken for. Only List
	// of the door fills it in; here it is always empty.
	Wake []number.N

	// WakeAt is the earliest time at which that agent waits to be woken, zero if
	// there is none. Only List of the door fills it in too.
	WakeAt time.Time
}

// In place of somebody who gets the item, these end it.
const (
	Done    = "done"
	Dropped = "dropped"
)

// The person hears through the manager: whatever would be told to him goes there.
const Person = agents.Person

// The roles that the Tracker treats in a way of their own.
const (
	Coordinator   = "coordinator"
	Manager       = "manager"
	Builder       = "builder"
	Reviewer      = "reviewer"
	Tester        = "tester"
	QALead        = "qa-lead"
	TestArchitect = "test-architect"
)

// Items does what the door of the Tracker says of items.
type Items struct {
	agents    agents.Door
	documents documents.Door
	waiting   waiting.Waiting // Until, End and Changed may call Met before they return
	look      func(a *storage.Act, n number.N) (number.State, bool)
	isChange  func(a *storage.Act, n number.N) bool
}

// New makes the part. look gives the state of anything that has a number.
func New(x agents.Door, d documents.Door, w waiting.Waiting,
	look func(a *storage.Act, n number.N) (number.State, bool), isChange func(a *storage.Act, n number.N) bool) Items {
	return Items{x, d, w, look, isChange}
}

// record is what is kept of an item. Its text lies in Documents, and what it
// waits for in internal/waiting.
type record struct {
	N                           number.N
	Project, Opener, From, With string
	Reason                      string // the text of the last pass
	State                       number.State
	Since                       time.Time

	// An order is an item for the role builder. Place: it is one of those that are
	// under way, from its start until its change is on main, whoever has it
	// meanwhile; the item of a red main is one from the time it is opened. Queued:
	// it waits only for a place, or for Fill to begin it.
	Place, Queued bool
	Effort        agents.Effort // as in Item

	// Next is whom the item was going to, or done or dropped, when a number turned
	// bad and it came back. It is empty if that was a builder. A pass with after
	// empties it, because it names anew who gets the item; a plain pass leaves it.
	Next string

	// GaveBack is the reviewer or tester who last passed the item to somebody else.
	// It is empty again once one who directs has given it to another one, as after a
	// reviewer that stopped.
	GaveBack string

	// Found is what reviewers and testers have opened while they had the item, or had
	// something found in it, but for its opener.
	Found []number.N

	Waited []number.N // as in Item

	// Now: whoever passed it on last did so for at once, not for later. Then it is his
	// word that brings the item to whoever gets it, otherwise that of the program.
	Now bool
}

// speaker is whose word the last pass is once it counts, "" for that of the program.
func (r record) speaker() string {
	if r.Now {
		return r.From
	}
	return ""
}

var (
	records = storage.Of[record]("tracker", "item")
	open    = records.Where(func(r record) bool { return r.State.Is == number.Open })
)

// Open makes an item.
func (t Items) Open(a *storage.Act, project, by, to, text string, after After, effort agents.Effort) number.N {
	return t.open(a, record{Project: project, Opener: by}, to, text, after, effort)
}

// OpenWithPlace makes an item that has a place from the start, so for a builder
// Fill begins it also if all places are taken, but not if there are none.
func (t Items) OpenWithPlace(a *storage.Act, project, by, to, text string) number.N {
	return t.open(a, record{Project: project, Opener: by, Place: true}, to, text, After{}, "")
}

// open gives the new item r its number and its text, and hands it to whoever gets it.
func (t Items) open(a *storage.Act, r record, to, text string, after After, effort agents.Effort) number.N {
	r.N = a.Number()
	t.write(a, r, r.Opener, text)
	if checks(t.role(a, r.Opener)) {
		t.found(a, r.Opener, r.N)
	}
	t.move(a, r, r.Opener, to, text, after, effort)
	return r.N
}

// found records n with each open item in which who has found it: he has that item, or
// something found in it, whose correction he looks at. Not one that he opened himself.
func (t Items) found(a *storage.Act, who string, n number.N) {
	held := t.Held(a, who)
	has := func(item number.N) bool { return slices.ContainsFunc(held, func(i Item) bool { return i.N == item }) }
	for _, r := range open.All(a) {
		if r.Opener != who && (has(r.N) || slices.ContainsFunc(r.Found, has)) {
			r.Found = append(r.Found, n)
			records.Put(a, r.N, r)
		}
	}
}

// Known refuses a name that nobody has in the project. What is to be given to him may start
// much later, and would then lie unnoticed.
func (t Items) Known(a *storage.Act, project, who string) error {
	if who == Person || t.agents.Knows(a, project, who) {
		return nil
	}
	return Nobody(who)
}

func (t Items) Pass(a *storage.Act, item number.N, by, to, text string, after After, effort agents.Effort) error {
	r, err := t.movable(a, item, by)
	if err != nil {
		return err
	}
	if to != "" && to != Done && to != Dropped {
		if err := t.Known(a, r.Project, to); err != nil {
			return err
		}
	}
	for _, n := range after.Numbers {
		if slices.Contains(t.withWaitedFor(a, []number.N{n}), item) {
			return fmt.Errorf("%d waits for %d", n, item) // neither would ever end
		}
	}
	had, waited := r.With, t.waits(a, r)
	if to == "" {
		to = r.Next
		if waited && !r.Queued { // whoever ends an order before it has begun wants no builder for it
			to, effort = r.With, r.Effort
		}
		if to == "" || to == by || to == Dropped {
			to = Done
		}
	}
	switch {
	case to == Done || to == Dropped:
		if who := t.judge(a, r, by); who != "" {
			to = who
		}
	case checks(t.role(a, by)) && to != by:
		r.GaveBack, r.Next = by, ""
	case t.directs(a, r.Project, by) && (checks(to) || checks(t.role(a, to))): // a role or an agent
		r.GaveBack = ""
	}
	if text != "" {
		t.write(a, r, by, added(t.text(a, r), by, text))
	}
	t.move(a, r, by, to, text, after, effort)

	// Only now is it certain who has the item: to may be a role, and after may be
	// good or bad already.
	r, _ = records.Get(a, item)
	heard := r.State.Is == number.Bad && had == r.Opener // from Met, that it was dropped
	if !waited && !heard && !t.knows(a, by, had) && (t.reader(a, r.With) != t.reader(a, had) || t.waits(a, r)) {
		t.tell(a, r.Project, by, had, taken(item, text), "")
	}
	return nil
}

func (t Items) Change(a *storage.Act, item number.N, by, text string) error {
	r, err := t.movable(a, item, by)
	if err != nil {
		return err
	}
	t.write(a, r, by, text)
	if !t.knows(a, by, r.With) && !t.waits(a, r) {
		t.tell(a, r.Project, by, r.With, message(r, by, by, text), "")
	}
	return nil
}

// Look gives one item. False: item is no item.
func (t Items) Look(a *storage.Act, item number.N) (Item, bool) {
	r, ok := records.Get(a, item)
	if !ok {
		return Item{}, false
	}
	return t.item(a, r), true
}

// List gives what is open in the project. State.Why of an item that waits says
// what is known of the numbers it waits for, or how many places are taken.
func (t Items) List(a *storage.Act, project string) []Item {
	var list []Item
	taken, _, _ := t.places(a, project)
	for _, r := range open.All(a) {
		if r.Project != project {
			continue
		}
		i := t.item(a, r)
		var whys []string
		for _, n := range i.After.Numbers {
			if state, _ := t.look(a, n); state.Why != "" {
				whys = append(whys, about(n, state.Why))
			}
		}
		if r.Queued {
			whys = append(whys, placesTaken(taken, t.Orders(a, project)))
		}
		i.State.Why = strings.Join(whys, "\n")
		list = append(list, i)
	}
	return list
}

// Held gives the open items that the agent has. One that waits is with nobody.
func (t Items) Held(a *storage.Act, agent string) []Item {
	var held []Item
	for _, r := range open.All(a) {
		if r.With == agent && !t.waits(a, r) {
			held = append(held, t.item(a, r))
		}
	}
	return held
}

// Met is called when the item id waits for nothing any more: all is good if bad is
// empty, otherwise bad is the reason, which the text keeps, and the item goes back
// to whoever passed it on. False: id is no item.
func (t Items) Met(a *storage.Act, id number.N, bad string) bool {
	r, ok := records.Get(a, id)
	if !ok {
		return false
	}
	r.Queued = false
	from := sender(r)
	if bad != "" {
		if !t.builds(a, r.With) { // nobody who hands in without a name means another builder
			r.Next = r.With
		}
		t.oldChoice(a, &r)
		t.assign(a, &r, r.From, "")
		from, _, _ = strings.Cut(bad, ":") // the number, because From is now he who reads it
		t.write(a, r, r.From, t.text(a, r)+"\n\n"+bad)
	}
	switch r.With {
	case Done:
		if findings := t.findings(a, r); len(findings) > 0 {
			r.Waited = append(r.Waited, findings...)
			records.Put(a, id, r)
			t.waiting.Until(a, id, findings, time.Time{})
			return true
		}
		r.State = number.State{Is: number.Good}
	case Dropped:
		r.State = number.State{Is: number.Bad, Why: r.Reason}
	case Builder:
		r.Queued = true
	default:
		if bad == "" && t.builds(a, r.From) && !t.builds(a, r.With) &&
			slices.ContainsFunc(r.Waited, func(n number.N) bool { return t.isChange(a, n) }) {
			r.Place = false // its change is on main
		}
		t.hand(a, r, from)
		return true
	}
	r.Since = waiting.Now()
	records.Put(a, id, r)
	if r.State.Is != number.Open {
		t.waiting.Changed(a, id)
	}
	// The program opens items too, by a name that is no agent but could be a role.
	if r.With == Dropped && !t.knows(a, r.From, r.Opener) && (r.Opener == Person || t.role(a, r.Opener) != "") {
		t.tell(a, r.Project, r.speaker(), r.Opener, dropped(r), "")
	}
	return true
}

// hand gives the item to r.With and tells him from whom or what it comes.
func (t Items) hand(a *storage.Act, r record, from string) {
	t.oldChoice(a, &r)
	r.Since = waiting.Now()
	if agent := t.tell(a, r.Project, r.speaker(), r.With, message(r, from, r.From, t.text(a, r)), r.Effort); agent != "" {
		r.With = agent
	}
	records.Put(a, r.N, r)
}

// Fill begins the orders that may begin, in every project. Nothing else begins one.
func (t Items) Fill(a *storage.Act) {
	var projects []string
	for _, r := range open.All(a) {
		if r.Queued && !slices.Contains(projects, r.Project) {
			projects = append(projects, r.Project)
		}
	}
	for _, project := range projects {
		t.fill(a, project)
	}
}

func (t Items) fill(a *storage.Act, project string) {
	orders := t.Orders(a, project)
	for {
		taken, next, ok := t.places(a, project)
		if !ok || orders == 0 || !next.Place && taken >= orders {
			return
		}
		next.Place, next.Queued = true, false
		t.hand(a, next, sender(next))
	}
}

// places gives how many places are taken, and the order that is next: one that
// has its place already or for which one with a place waits, also through others,
// or else the oldest. False: none is queued.
func (t Items) places(a *storage.Act, project string) (taken int, next record, ok bool) {
	var first []number.N // all with a place
	for _, r := range open.All(a) {
		if r.Project == project && r.Place {
			first = append(first, r.N)
		}
	}
	taken = len(first)
	first = t.withWaitedFor(a, first)
	for _, r := range open.All(a) {
		if r.Project != project {
			continue
		}
		r.Place = slices.Contains(first, r.N)
		if r.Queued && (!ok || r.Place && !next.Place) {
			next, ok = r, true
		}
	}
	return taken, next, ok
}

// withWaitedFor adds to these numbers all that they wait for, also through others.
func (t Items) withWaitedFor(a *storage.Act, all []number.N) []number.N {
	for i := 0; i < len(all); i++ {
		numbers, _ := t.waiting.Left(a, all[i])
		for _, n := range numbers {
			if !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
	}
	return all
}

// findings gives what the item still has to wait for, whoever ends it: all that was
// found in it and is open. Not one that itself waits for this item: they would wait
// for each other for ever.
func (t Items) findings(a *storage.Act, r record) []number.N {
	return slices.DeleteFunc(slices.Clone(r.Found), func(n number.N) bool {
		f, _ := records.Get(a, n)
		return f.State.Is != number.Open || slices.Contains(t.withWaitedFor(a, []number.N{n}), r.N)
	})
}

// judge gives the reviewer or tester to whom the item goes on when by would end it:
// who gave it back, then who opened it. "": by may end it.
func (t Items) judge(a *storage.Act, r record, by string) string {
	switch {
	case by == r.Opener || t.directs(a, r.Project, by):
		return ""
	case r.GaveBack != "" && by != r.GaveBack:
		return r.GaveBack
	case checks(t.role(a, r.Opener)):
		return r.Opener
	}
	return ""
}

// assign keeps the last builder choice when the order goes on to somebody else.
func (t Items) assign(a *storage.Act, r *record, to string, effort agents.Effort) {
	r.With = to
	if to == Builder {
		r.Effort = effort.For(to)
	} else if agent, _ := t.agents.Look(a, to); agent.Effort != "" {
		r.Effort = agent.Effort
	}
}

// An order from before choices has no Effort, even while it waits for a builder.
func (t Items) oldChoice(a *storage.Act, r *record) {
	if r.Effort == "" {
		t.assign(a, r, r.With, "")
	}
}

// move records who gets the item, and from whom. Met does the rest, maybe before
// Until returns, so nobody may record the r of before after this. Whoever hands
// something over himself that waits for nothing, and did not before, is not told.
func (t Items) move(a *storage.Act, r record, by, to, reason string, after After, effort agents.Effort) {
	t.assign(a, &r, to, effort)
	r.From, r.Reason, r.Since = by, reason, waiting.Now()
	r.Queued, r.Waited = false, after.Numbers
	r.Now = after.Time.IsZero() && !slices.ContainsFunc(after.Numbers, func(n number.N) bool {
		state, _ := t.look(a, n)
		return state.Is != number.Good
	})
	if len(r.Waited) > 0 || !after.Time.IsZero() {
		r.Next = ""
	}
	records.Put(a, r.N, r)
	if len(after.Numbers) == 0 && after.Time.IsZero() && t.knows(a, by, to) && !t.waits(a, r) {
		return
	}
	t.waiting.Until(a, r.N, after.Numbers, after.Time)
}

// movable gives the item if by may pass or change it. The error says how the item
// stands. While it waits, whoever passed it on counts as having it, because it
// would come back to him.
func (t Items) movable(a *storage.Act, item number.N, by string) (record, error) {
	r, ok := records.Get(a, item)
	if !ok {
		return r, noItem(item)
	}
	switch r.State.Is {
	case number.Good:
		return r, errors.New(stands(item, Done))
	case number.Bad:
		return r, errors.New(stands(item, Dropped+": "+r.State.Why))
	}
	t.oldChoice(a, &r)
	has, how := r.With, "with "+r.With
	if t.waits(a, r) {
		has = r.From
		how += ", from " + r.From
	}
	if by == has || by == r.Opener || t.directs(a, r.Project, by) {
		return r, nil
	}
	if agent, ok := t.agents.Look(a, by); ok && agent.Project != r.Project {
		how += ", in the project " + r.Project // the number was a slip
	}
	return r, errors.New(stands(item, how))
}

// tell has by say it, and gives the agent that has the message. What is for the person the manager
// gets, but it gives "" then: the item stays with the person.
func (t Items) tell(a *storage.Act, project, by, who, text string, effort agents.Effort) string {
	if who == Person {
		t.agents.Tell(a, project, by, Manager, text, "")
		return ""
	}
	return t.agents.Tell(a, project, by, who, text, effort)
}

// knows says that who need not be told what by does: it is himself, or by is the
// manager, who would be told in place of the person.
func (t Items) knows(a *storage.Act, by, who string) bool {
	return by == who || who == Person && t.role(a, by) == Manager
}

// reader gives who reads what is told to who. An item that goes from the person to
// the manager, or back, keeps its reader, so it is not taken from him.
func (t Items) reader(a *storage.Act, who string) string {
	if who == Person || t.role(a, who) == Manager {
		return Manager
	}
	return who
}

// role gives the role of an agent, "" if who is none.
func (t Items) role(a *storage.Act, who string) string {
	if agent, ok := t.agents.Look(a, who); ok {
		return agent.Role
	}
	return ""
}

// builds says whether who is a builder: the role or an agent of it.
func (t Items) builds(a *storage.Act, who string) bool {
	return who == Builder || t.role(a, who) == Builder
}

// checks says whether the role is one of a reviewer or a tester. Its last word says
// so, because a project can write roles of its own, such as security-reviewer.
func checks(role string) bool {
	last := role[strings.LastIndex(role, "-")+1:]
	return last == Reviewer || last == Tester
}

// directs says whether who may move and end every item of the project: its coordinator,
// manager and QA lead, and the person in every project. A review waits for its findings
// also if one of them ends it.
func (t Items) directs(a *storage.Act, project, who string) bool {
	agent, ok := t.agents.Look(a, who)
	return who == Person || ok && agent.Project == project &&
		(agent.Role == Coordinator || agent.Role == Manager || agent.Role == QALead)
}

// waits says whether nobody has the item yet: it waits for numbers, for a time or
// for a place.
func (t Items) waits(a *storage.Act, r record) bool {
	numbers, at := t.waiting.Left(a, r.N)
	return r.Queued || len(numbers) > 0 || !at.IsZero()
}

func (t Items) item(a *storage.Act, r record) Item {
	t.oldChoice(a, &r)
	numbers, at := t.waiting.Left(a, r.N)
	return Item{N: r.N, Effort: r.Effort, Project: r.Project, Opener: r.Opener, From: r.From, With: r.With, Text: t.text(a, r),
		After: After{numbers, at}, State: r.State, Since: r.Since, Waits: t.waits(a, r), Waited: r.Waited}
}

func (t Items) text(a *storage.Act, r record) string {
	now, _ := t.documents.Read(a, r.Project, document(r.N), 0)
	return now.Text
}

func (t Items) write(a *storage.Act, r record, by, text string) {
	now, _ := t.documents.Read(a, r.Project, document(r.N), 0)
	if _, err := t.documents.Write(a, r.Project, document(r.N), text, by, now.Version); err != nil {
		panic(fmt.Sprintf("tracker: write the text of %d: %v", r.N, err)) // read in the same act
	}
}

func document(n number.N) string { return fmt.Sprintf("item %d", n) }
