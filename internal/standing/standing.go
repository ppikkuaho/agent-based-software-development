// Package standing knows how a project stands: what its owners say at about the
// same moment, and what follows from that. It decides and changes nothing.
package standing

import (
	"fmt"
	"slices"
	"time"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/work"
)

// View is what the owners said at about the same moment.
type View struct {
	Project   project.Project
	Entered   bool          // into production
	Open      []work.Matter // empty also if a part that it follows from is Unread
	Progress  []work.AssignmentProgress
	Tickets   []work.TicketProgress
	Orders    work.Orders
	Decisions []work.Decision
	Findings  []work.FindingProgress
	Duties    []work.Duty
	Agents    []work.Agent
	Due       []work.Party
	Untaken   []work.Untaken  // somebody tried to deliver them
	Pending   []work.Message  // the first for each conversation, also if nobody has tried
	Untold    []work.Trial    // failures without a message yet
	Working   map[string]bool // by ticket and by job
	Continued bool
	Unread    map[string]error // by part: progress, tickets, orders, decisions, findings, roles, messages, presence
}

// Pause is the time between two looks.
var Pause = 300 * time.Millisecond

// Of says how the project stands. It looks again while work seems to be left
// alone. The records and the locks cannot be read in one moment, and between
// two turns nobody holds a lock. So what is left alone in two looks running is left alone.
func Of(p project.Project) (*View, error) {
	v, err := look(p)
	for range 4 {
		if err != nil || len(v.alone()) == 0 {
			break
		}
		before := v.alone()
		time.Sleep(Pause)
		if v, err = look(p); err == nil && !slices.ContainsFunc(v.alone(), func(what string) bool { return !slices.Contains(before, what) }) {
			break
		}
	}
	return v, err
}

func look(p project.Project) (*View, error) {
	s, err := work.Snapshot(p)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	inv, err := s.Inspect()
	if err != nil {
		return nil, err
	}
	v := &View{Project: p, Entered: inv.Entry != nil, Working: map[string]bool{}, Unread: map[string]error{}}
	if !v.Entered {
		return v, nil
	}
	read(v, "progress", &v.Progress, s.Progress)
	read(v, "tickets", &v.Tickets, s.Tickets)
	read(v, "orders", &v.Orders, s.Orders)
	read(v, "decisions", &v.Decisions, s.Decisions)
	read(v, "findings", &v.Findings, s.OpenFindings)
	read(v, "roles", &v.Duties, s.Duties)
	read(v, "roles", &v.Agents, s.Agents)
	read(v, "roles", &v.Due, s.Due)
	if v.Complete() { // Otherwise nobody can say what is open.
		v.Open = work.Matters(v.Progress, v.Tickets, v.Orders, v.Decisions, v.Findings, v.Duties, v.Due)
	}
	read(v, "messages", &v.Untaken, s.Untaken)
	read(v, "messages", &v.Pending, s.PendingRecipients)
	read(v, "messages", &v.Untold, s.UntoldFailures)
	v.Orders.Paused = inv.Paused // also if the orders cannot be read
	here, err := execution.Present(p)
	if err != nil {
		v.Unread["presence"] = err
		return v, nil
	}
	for _, t := range v.Tickets {
		v.ask(t.Ticket, func() (bool, error) { return here.Ticket(t) })
	}
	for _, a := range v.Agents {
		v.ask(a.Job, func() (bool, error) { return here.Role(a) })
	}
	read(v, "presence", &v.Continued, func() (bool, error) { return here.Continued(v.Tickets, v.Agents) })
	return v, nil
}

// Complete says that all of Work's own records could be read. Only then can
// anybody say whether something is unfinished.
func (v *View) Complete() bool {
	for part := range v.Unread {
		if part != "presence" {
			return false
		}
	}
	return true
}

func read[T any](v *View, part string, into *T, question func() (T, error)) {
	answer, err := question()
	if err != nil {
		v.Unread[part] = err
		return
	}
	*into = answer
}

func (v *View) ask(what string, atWork func() (bool, error)) {
	busy, err := atWork()
	if err != nil {
		v.Unread["presence"] = err
	}
	v.Working[what] = v.Working[what] || busy
}

// Busy counts the agents at work. It does not say that production goes on.
func (v *View) Busy() int {
	busy := 0
	for _, held := range v.Working {
		if held {
			busy++
		}
	}
	return busy
}

// alone names the open assignments that nobody works on, and production itself
// if nothing continues it. During a pause that is as it should be.
func (v *View) alone() []string {
	var all []string
	for _, t := range v.Tickets {
		if t.State == work.Assigned && !v.Working[t.Ticket] {
			all = append(all, fmt.Sprint("ticket ", t.Attempt))
		}
	}
	for _, d := range v.Duties {
		if d.WaitsFor == nil && !v.Working[d.Job] {
			all = append(all, d.Job+" "+d.Decision)
		}
	}
	if v.Entered && !v.Orders.Paused && !v.Continued {
		all = append(all, "production")
	}
	return all
}

// Moves says whether something is left that goes on without a decision.
func (v *View) Moves() bool {
	return len(v.Duties)+len(v.Due) > 0 ||
		slices.ContainsFunc(v.Tickets, func(t work.TicketProgress) bool { return t.State != work.Halted }) ||
		slices.ContainsFunc(v.Orders.Orders, func(o work.OrderProgress) bool { return o.Needs == "" })
}

// Stages counts the stages that are closed, and all of them.
func (v *View) Stages() (closed, all int) {
	for _, a := range v.Progress {
		for _, s := range a.Stages {
			all++
			if s.State == work.Closed {
				closed++
			}
		}
	}
	return closed, all
}

// Unplanned names the first stage that no plan has, if such stages are all that
// is left. Only a plan helps then. It is empty as long as anything else is open,
// or gui2 continue has something to deliver. Only the user starts the manager.
func (v *View) Unplanned() string {
	var names []string
	for _, a := range v.Progress {
		for _, s := range a.Stages {
			if a.State == work.Planned && s.State != work.Closed && !s.Replaced && s.Tickets == 0 {
				names = append(names, s.Stage)
			}
		}
	}
	delivers := len(v.Untold) > 0 || slices.ContainsFunc(v.Pending, func(m work.Message) bool { return m.Recipient() != v.Project.Manager })
	if len(names) == 0 || len(names) != len(v.Open) || v.Unread["presence"] != nil || v.Busy() > 0 || delivers { // Open has each of them once, and all that moves.
		return ""
	}
	return names[0]
}

// Conclusion is how the project stands, in a word or two.
type Conclusion string

const (
	NotBegun Conclusion = "not begun"
	Paused   Conclusion = "paused"
	Finished Conclusion = "finished"
	Running  Conclusion = "running" // Also if the locks could not be read, see Unread.
	Stopped  Conclusion = "stopped" // Unfinished, or not Complete, and nothing continues it.
)

func (v *View) Conclusion() Conclusion {
	_, stages := v.Stages()
	switch {
	case !v.Entered:
		return NotBegun
	case v.Orders.Paused:
		return Paused
	case v.Complete() && len(v.Open) == 0 && stages > 0:
		return Finished
	case v.Continued || v.Unread["presence"] != nil:
		return Running
	}
	return Stopped
}

// Quiet says that nobody is working and nothing waits.
func (v *View) Quiet() bool {
	return v.Unread["presence"] == nil && v.Busy() == 0 && len(v.Pending)+len(v.Untold) == 0
}
