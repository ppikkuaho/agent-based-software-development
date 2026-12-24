package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// status prints one page for a person: how the project stands. Each owner
// answers for its own facts and this joins them. It decides and changes
// nothing. It has names and titles, and no ID of a commit, design or session.
func status(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	v, err := settled(p)
	if err != nil {
		return err
	}
	_, err = fmt.Print(v.page(time.Now()))
	return err
}

// view is what the owners said at about the same moment.
type view struct {
	p         project.Project
	entered   bool // into production
	progress  []work.AssignmentProgress
	tickets   []work.TicketProgress
	orders    work.Orders
	decisions []work.Decision
	findings  []work.FindingProgress
	duties    []work.Duty
	agents    []work.Agent
	due       []work.Party
	untaken   []work.Untaken
	working   map[string]bool // by ticket and by job
	begun     map[string]bool // by ticket: an unfinished check of it was begun in the background
	followed  map[string]bool // and a process sees to it
	continued bool
	untold    bool // nobody works, and gui2 continue would tell or assign somebody something
	queue     map[string]integration.Progress
	checks    map[string][]development.Open // by ticket
	unread    map[string]error              // the parts that could not be read
}

// settled looks again while work seems to be left alone. The records and the
// locks cannot be read in one moment, and between two turns nobody holds a
// lock. So what is left alone in two looks running is left alone.
func settled(p project.Project) (*view, error) {
	v, err := look(p)
	for range 4 {
		if err != nil || len(v.alone()) == 0 {
			break
		}
		before := v.alone()
		time.Sleep(300 * time.Millisecond)
		if v, err = look(p); err == nil && !slices.ContainsFunc(v.alone(), func(what string) bool { return !slices.Contains(before, what) }) {
			break
		}
	}
	if err == nil && v.entered {
		err = v.outside()
	}
	return v, err
}

func look(p project.Project) (*view, error) {
	s, err := work.Snapshot(p)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	inv, err := s.Inspect()
	if err != nil {
		return nil, err
	}
	v := &view{p: p, entered: inv.Entry != nil, working: map[string]bool{}, begun: map[string]bool{}, followed: map[string]bool{}, unread: map[string]error{}}
	if !v.entered {
		return v, nil
	}
	read(v, "progress", &v.progress, s.Progress)
	read(v, "tickets", &v.tickets, s.Tickets)
	read(v, "orders", &v.orders, s.Orders)
	read(v, "decisions", &v.decisions, s.Decisions)
	read(v, "findings", &v.findings, s.OpenFindings)
	read(v, "roles", &v.duties, s.Duties)
	read(v, "roles", &v.agents, s.Agents)
	read(v, "roles", &v.due, s.Due)
	read(v, "messages", &v.untaken, s.Untaken)
	v.orders.Paused = inv.Paused // also if the orders cannot be read
	here, err := execution.Present(p)
	dir, e := p.ExistingOperations()
	err = errors.Join(err, e)
	if err != nil {
		v.unread["presence"] = err
		return v, nil
	}
	for _, t := range v.tickets {
		v.ask(t.Ticket, here.Ticket)
		if t.Target == nil || t.State == work.Submitted {
			continue
		}
		begun, err := development.GoCheck{Runs: filepath.Join(dir, "runs")}.Background(t.Target.Root, t.Number)
		if err != nil {
			v.unread["checks"] = err
		}
		for _, b := range begun {
			v.begun[t.Ticket] = v.begun[t.Ticket] || b.Outcome == ""
			v.followed[t.Ticket] = v.followed[t.Ticket] || b.Outcome == "" && b.Followed
		}
	}
	for _, a := range v.agents {
		v.ask(a.Job, here.Role)
	}
	read(v, "presence", &v.continued, here.Continued)
	if v.unread["presence"] == nil && !v.orders.Paused && !v.continued && !v.anybody() {
		read(v, "notices", &v.untold, func() (bool, error) { return execution.Untold(p, s) }) // It changes the snapshot.
	}
	return v, nil
}

// complete says that all of Work's own records could be read. Only then can the
// page say whether something is unfinished.
func (v *view) complete() bool {
	for part := range v.unread {
		if part != "presence" && part != "queue" && part != "checks" {
			return false
		}
	}
	return true
}

func read[T any](v *view, part string, into *T, question func() (T, error)) {
	answer, err := question()
	if err != nil {
		v.unread[part] = err
		return
	}
	*into = answer
}

func (v *view) ask(what string, held func(string) (bool, error)) {
	busy, err := held(what)
	if err != nil {
		v.unread["presence"] = err
	}
	v.working[what] = v.working[what] || busy
}

// outside asks the merge queue and the pool of machines. Either may be slow or
// not there, and the page comes all the same. It fails only if it is interrupted.
func (v *view) outside() error {
	set, err := execution.ReadSettings(v.p)
	dir, e := v.p.ExistingOperations()
	if err = errors.Join(err, e); err != nil {
		v.unread["queue"], v.unread["checks"] = err, err
		return nil
	}
	if set.Path != "" {
		os.Setenv("PATH", set.Path) // where production finds git and the pool
	}
	q := integration.Queue{Authority: set.Authority, State: set.QueueState}
	runs := development.GoCheck{Runs: filepath.Join(dir, "runs")}
	read(v, "queue", &v.queue, func() (map[string]integration.Progress, error) { return within(q.Progress) })
	stopped, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop() // Until then the questions are ended with the page.
	ctx, cancel := context.WithTimeout(stopped, patience)
	defer cancel()
	pool := development.NewPool(ctx)
	v.checks = map[string][]development.Open{}
	var all sync.WaitGroup
	var one sync.Mutex
	for _, t := range v.tickets {
		all.Add(1)
		go func() {
			defer all.Done()
			var open []development.Open
			var err error
			if at := v.queue[t.Stream]; t.State == work.Submitted && at.State == integration.Checking {
				open, err = runs.Merged(pool, at.Tip)
			} else if t.Target != nil && t.State != work.Submitted {
				open, err = runs.Worktree(pool, t.Target.Root, t.Number)
			}
			one.Lock()
			defer one.Unlock()
			if v.checks[t.Ticket] = open; err != nil {
				v.unread["checks"] = err
			}
		}()
	}
	all.Wait()
	if stopped.Err() != nil {
		return errors.New("interrupted")
	}
	return nil
}

// patience is how long the page waits for the pool, for all checks together.
// With the rest of the page that stays within 15 s.
var patience = 14 * time.Second

func within[T any](question func() (T, error)) (T, error) {
	const limit = 15 * time.Second
	type answer struct {
		value T
		err   error
	}
	got := make(chan answer, 1)
	go func() {
		value, err := question()
		got <- answer{value, err}
	}()
	select {
	case a := <-got:
		return a.value, a.err
	case <-time.After(limit):
		var none T
		return none, fmt.Errorf("no answer within %s", limit)
	}
}

// anybody says whether an agent works or a check is followed. The end of either
// continues production.
func (v *view) anybody() bool {
	for _, busy := range []map[string]bool{v.working, v.followed} {
		for _, yes := range busy {
			if yes {
				return true
			}
		}
	}
	return false
}

// checked says that an implementer may have ended its turn until its check has
// ended. One that nobody follows yet is sent by whoever continues production.
func (v *view) checked(ticket string) bool {
	return v.followed[ticket] || v.begun[ticket] && (v.continued || v.orders.Paused)
}

// alone names the open assignments that nobody works on, and production itself
// if nothing continues it. During a pause that is as it should be.
func (v *view) alone() []string {
	var all []string
	for _, t := range v.tickets {
		if (t.State == work.Assigned || t.State == work.Again) && !v.working[t.Ticket] && !v.checked(t.Ticket) {
			all = append(all, fmt.Sprint("ticket ", t.Attempt))
		}
	}
	for _, d := range v.duties {
		if d.WaitsFor == nil && !v.working[d.Job] {
			all = append(all, d.Job+" "+d.Decision)
		}
	}
	if v.entered && !v.orders.Paused && !v.continued && !v.anybody() {
		all = append(all, "production")
	}
	return all
}

// moves says whether something is left that goes on without a decision.
func (v *view) moves() bool {
	return len(v.duties)+len(v.due) > 0 ||
		slices.ContainsFunc(v.tickets, func(t work.TicketProgress) bool { return t.State != work.Refusal && t.State != work.Halted }) ||
		slices.ContainsFunc(v.orders.Orders, func(o work.OrderProgress) bool { return o.Needs == "" })
}

func (v *view) page(now time.Time) string {
	w := &writer{now: now}
	date := now.Format("Monday 2 January 2006, 15:04")
	name := "Project " + v.p.Name
	w.line(name + strings.Repeat(" ", max(2, wide-utf8.RuneCountInString(name+date))) + date)
	w.line(v.p.Workspace)
	w.line("")
	v.headline(w)
	v.waiting(w)
	if !v.entered {
		return w.String()
	}
	v.stages(w)
	v.underWay(w)
	v.ordered(w)
	v.found(w)
	return w.String()
}

func (v *view) headline(w *writer) {
	if !v.entered {
		w.text(0, "Production has not begun. The manager and you are still agreeing on the work.")
		w.text(0, "To talk to the manager: "+v.command("resume"))
		return
	}
	if err := v.unread["presence"]; err != nil {
		w.unread("Who is working", err)
	}
	closed, stages, unplanned := 0, 0, 0
	for _, a := range v.progress {
		if a.State != work.Planned && a.State != work.Replaced {
			unplanned++
		}
		for _, s := range a.Stages {
			stages++
			if s.State == work.Closed {
				closed++
			}
		}
	}
	nothing := v.complete() && !v.moves() && len(v.tickets)+len(v.decisions)+len(v.findings)+len(v.orders.Orders)+len(v.orders.Unordered) == 0
	o := v.orders
	switch {
	case o.Paused:
		busy := 0
		for _, held := range v.working {
			if held {
				busy++
			}
		}
		w.text(0, "Production is paused. Nothing new starts, is merged or is told until the manager resumes it.")
		if busy > 0 {
			w.text(0, "Running agents finish their turn. Still working: "+count(busy, "agent")+".")
		} else {
			w.text(0, "Nobody is working.")
		}
		w.text(0, "To talk to the manager: "+v.command("resume"))
		return
	case nothing && stages > 0 && closed == stages && unplanned == 0:
		text := fmt.Sprintf("Everything planned is finished: %d of %d stages are closed.", closed, stages)
		if v.unread["presence"] == nil && !v.anybody() && len(v.untaken) == 0 && !v.untold {
			text += " Nobody is working and nothing waits."
		}
		w.text(0, text)
		if v.untold {
			w.text(0, "Not everybody has been told of it yet. To tell them: "+v.command("continue"))
		}
		return
	case v.continued || v.anybody() || v.unread["presence"] != nil:
		text := "Production is running."
		if v.unread["presence"] != nil {
			text = "Production has begun."
		}
		if o.Slots != nil {
			text += fmt.Sprintf(" Implementer places taken: %d of %d.", o.Taken, *o.Slots)
		}
		w.text(0, text)
	case !v.complete():
		w.text(0, "Nobody is working. Some records could not be read, so this page cannot say whether everything is finished.")
		w.text(0, "To look for work that can go on: "+v.command("continue"))
	case !v.moves() && !v.untold && len(v.decisions) > 0:
		w.text(0, "Nobody is working. Production goes on once somebody has decided what is listed next.")
	default:
		w.text(0, "Production has stopped with unfinished work, and nothing is continuing it.")
		w.text(0, "To continue: "+v.command("continue"))
	}
}

func (v *view) command(action string) string {
	path := v.p.Workspace
	if strings.ContainsFunc(path, func(r rune) bool { return !strings.ContainsRune("/._-+,:@%", r) && !alphanumeric(r) }) {
		path = "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
	return "gui2 " + action + " " + path
}

func alphanumeric(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

func (v *view) waiting(w *writer) {
	w.section("WAITS FOR A DECISION")
	w.failed("What waits for a decision", v.unread["decisions"])
	names := map[string]string{work.Manager: "Manager", work.Coordinator: "Coordinator"}
	for _, d := range v.decisions {
		w.row(2, 13, names[d.To], v.decision(w, d))
	}
	w.failed("Which messages are not delivered", v.unread["messages"])
	w.failed("Whether everybody has been told", v.unread["notices"])
	for _, m := range v.untaken {
		messages := count(m.Count, "message")
		if m.To.Role == work.Manager {
			w.text(2, "The manager is not running and has not read "+messages+". To continue: "+v.command("resume"))
		} else {
			w.text(2, fmt.Sprintf("%s for %s cannot be delivered%s", messages, who(m.To), v.undelivered(m)))
		}
	}
	questions := "If the manager has questions for you, they are in " + v.p.Records.CurrentWork
	if w.heading == "" {
		w.text(2, questions)
		return
	}
	w.heading = "" // Nobody has to decide anything.
	w.text(0, questions)
}

// undelivered says why, and who has to act.
func (v *view) undelivered(m work.Untaken) string {
	switch {
	case strings.HasPrefix(m.Problem, sessions.Gone):
		decider := "The coordinator"
		if m.To.Role == work.Coordinator {
			decider = "The manager"
		}
		return ": its conversation was deleted from this computer. " + decider + " has to decide what becomes of its work."
	case strings.Contains(m.Problem, "commands without a result"): // recorded by builds before 84fc7ac
		text := " yet: that agent was stopped in the middle of a command. GUI 2 wakes it again and tells it so. Nobody has to decide anything."
		if !v.continued {
			text += " To do that now: " + v.command("continue")
		}
		return text
	}
	return fmt.Sprintf(". The reason that was recorded: %q", plain(m.Problem))
}

func (v *view) decision(w *writer, d work.Decision) string {
	at, since := w.at(d.Since), w.since(d.Since)
	switch d.Kind {
	case work.Undecided:
		return fmt.Sprintf("Release the part %q of the architecture for work, or return it. It was handed in %s.", d.Name, at)
	case work.Held:
		return fmt.Sprintf("Release the part %q of the architecture for work, or return it. It is on hold %s.", d.Name, since)
	case work.Designed:
		return fmt.Sprintf("Release the design %q for work, or return it. It was handed in %s.", d.Name, at)
	case work.DesignHeld:
		return fmt.Sprintf("Release the design %q for work, or return it. It is on hold %s.", d.Name, since)
	case work.Halted:
		return fmt.Sprintf("Keep or withdraw the ticket %q, on which work had begun. It stands still %s, because %s.", d.Name, since, d.Detail)
	case work.Confirm:
		return fmt.Sprintf("Say whether the %s %q still fits. Its design was released again %s.", d.Detail, d.Name, at)
	case work.Unstaffed:
		return "Say how many implementers may work at once. Orders wait for that " + since + "."
	case work.Assessable:
		return fmt.Sprintf("Judge the stage %q. Everything planned for it is merged %s.", d.Name, since)
	case work.Refusal:
		return fmt.Sprintf("Say how the ticket %q goes on. It was not merged %s, because %s.", d.Name, at, because(d.Detail))
	}
	what := map[string]string{
		work.FindingUndecided:     "Decide about a finding in %q",
		work.FindingInvestigated:  "Finish the investigation of a finding in %q",
		work.FindingReferred:      "Decide about a finding in %q, passed on by the coordinator",
		work.CorrectionUnordered:  "Order the correction of a finding in %q",
		work.CorrectionUnresolved: "Decide again about a finding in %q, whose correction was not enough",
		work.CorrectionWithdrawn:  "Decide again about a finding in %q, whose correction was withdrawn",
	}[d.Kind]
	if what == "" {
		return fmt.Sprintf("%s: %q, %s.", d.Kind, d.Name, since)
	}
	return fmt.Sprintf(what+", open %s: %q", d.Name, since, line(d.Detail))
}

func (v *view) stages(w *writer) {
	w.section("PROGRESS")
	w.failed("The progress", v.unread["progress"])
	said := map[string]string{
		work.Undecided: "waits for the manager's decision", work.Held: "on hold, waits for the manager", work.Returned: "returned to the architect",
		work.WaitsDesigner: "waits for a designer", work.BeingDesigned: "being designed", work.Designed: "designed, waits for the manager",
		work.DesignHeld: "designed, on hold, waits for the manager", work.DesignReturned: "returned to its designer",
		work.BeingPlanned: "designed, being planned", work.Replaced: "no longer in the current architecture", work.Planned: "",
	}
	first := 20
	for _, a := range v.progress {
		for _, s := range a.Stages {
			first = max(first, min(34, utf8.RuneCountInString(s.Stage)+2))
		}
	}
	if len(v.progress) == 0 && v.unread["progress"] == nil {
		w.text(2, "The architecture is not handed in yet, so nothing is planned.")
	}
	for _, a := range v.progress {
		w.row(2, first+2, a.Name, said[a.State])
		for _, s := range a.Stages {
			state := s.State
			if detail := v.stage(s); detail != "" {
				state = fmt.Sprintf("%-21s%s", state, detail)
			}
			w.row(4, first, s.Stage, state)
		}
	}
}

func (v *view) stage(s work.StageProgress) string {
	var parts []string
	replaced := ""
	if s.Replaced {
		replaced = ", its design was replaced"
	}
	merged := fmt.Sprintf("%d of %s merged", s.Merged, count(s.Tickets, "ticket"))
	switch s.State {
	case work.Closed:
	case work.Accepted:
		findings := 0
		for _, o := range s.Open {
			switch o.Kind {
			case work.OpenFinding:
				findings++
			case work.OpenTicket:
				parts = append(parts, fmt.Sprintf("ticket %q", short(o.Name)))
			case work.OpenReview:
				parts = append(parts, reviewName(o.Name))
			}
		}
		if findings > 0 {
			parts = append(parts, count(findings, "finding"))
		}
		return "still open: " + strings.Join(parts, ", ") + replaced
	default:
		parts = append(parts, merged)
		for _, name := range s.After {
			parts = append(parts, fmt.Sprintf("after %q", name))
		}
	}
	return strings.TrimPrefix(strings.Join(parts, ", ")+replaced, ", ")
}

func (v *view) underWay(w *writer) {
	w.section("UNDER WAY")
	w.failed("The tickets", v.unread["tickets"])
	w.failed("The merge queue", v.unread["queue"])
	w.failed("The checks", v.unread["checks"])
	for _, t := range v.tickets {
		text := v.ticket(w, t)
		for _, c := range v.checks[t.Ticket] {
			text += " " + check(w, c)
		}
		w.row(2, 21, t.Title, text)
	}
	w.failed("The other roles", v.unread["roles"])
	owing := map[string]bool{}
	for _, d := range v.duties {
		owing[d.Job] = true
		text := duty(d) + " " + w.since(d.Since) + "."
		switch {
		case v.working[d.Job]:
		case d.WaitsFor != nil:
			text += " It waits for an answer from " + who(*d.WaitsFor) + "."
		default:
			text += v.nobody()
		}
		w.row(2, 21, title(d.Party), text)
	}
	for _, a := range v.agents {
		if v.working[a.Job] && !owing[a.Job] {
			text := "Is working."
			if a.About != "" {
				text = fmt.Sprintf("Is working on %q.", a.About)
			}
			w.row(2, 21, title(a.Party), text)
		}
	}
	for _, p := range v.due {
		text := "Is about to start"
		if v.orders.Paused {
			text = "Starts after the pause"
		} else if !v.continued && !v.anybody() {
			text = "Starts when production continues"
		}
		if p.About != "" {
			text += fmt.Sprintf(", for %q", p.About)
		}
		w.row(2, 21, title(p), text+".")
	}
}

func (v *view) nobody() string {
	if v.unread["presence"] != nil {
		return ""
	}
	return " Nobody is working on it at the moment."
}

// rests is why no implementer works on a ticket that one has.
func (v *view) rests(ticket string) string {
	switch {
	case !v.checked(ticket):
		return v.nobody()
	case v.followed[ticket]:
		return " The implementer has stopped until its check has ended."
	case v.orders.Paused:
		return " The implementer has stopped until its check has ended. The check goes on after the pause."
	}
	return " The implementer has stopped until its check has ended. The check is about to be picked up."
}

func (v *view) ticket(w *writer, t work.TicketProgress) string {
	attempt := ""
	if t.Number > 1 {
		attempt = fmt.Sprintf(" This is attempt %d.", t.Number)
	}
	switch t.State {
	case work.Assigned:
		if v.working[t.Ticket] {
			return "An implementer is working on it " + w.since(t.Since) + "."
		}
		return "Given to an implementer " + w.at(t.Since) + " and not finished." + v.rests(t.Ticket)
	case work.Again:
		text := fmt.Sprintf("Returned to its implementer %s for attempt %d: the one before was not merged, because %s.", w.at(t.Since), t.Number, because(t.Detail))
		if v.working[t.Ticket] {
			return text + " The implementer is working on it."
		}
		return text + v.rests(t.Ticket)
	case work.Asking:
		return "Its implementer waits for an answer from " + who(*t.WaitsFor) + ", asked " + w.at(t.Since) + "." + attempt
	case work.Refusal:
		return "Not merged " + w.at(t.Since) + ", because " + because(t.Detail) + ". The coordinator has to say how it goes on." + attempt
	case work.Halted:
		return "Stands still " + w.since(t.Since) + ", because " + t.Detail + ". The manager has to decide about it." + attempt
	}
	text := "Submitted by its implementer " + w.at(t.Since) + "."
	at, known := v.queue[t.Stream]
	switch {
	case v.unread["queue"] != nil:
	case at.State == integration.InLine:
		text += " It waits for its turn in the merge queue."
	case at.State == integration.Checking:
		text += " The merge queue is checking it " + w.since(at.Since) + "."
	case at.State == integration.Ended:
		text += " The merge queue is done with it, and the result is about to be recorded."
	case t.Stream != "" && !known:
		text += " It was offered to the merge queue, which does not list it yet."
	case v.orders.Paused:
		text += " It goes to the merge queue after the pause."
	case v.continued || v.anybody():
		text += " It is about to go to the merge queue."
	default:
		text += " It goes to the merge queue when production continues."
	}
	return text + attempt
}

func check(w *writer, c development.Open) string {
	what := "Its check"
	if c.Check != "" {
		what = fmt.Sprintf("Its check %q", c.Check)
	} else if c.Typed {
		what = "A command of its implementer"
	}
	place, machine := "another machine", c.Machine
	if c.On == "mac" {
		place, machine = "the Mac", "the Mac"
	}
	asked := what + " was asked for " + w.moment("at", c.Asked)
	switch c.State {
	case development.Unsent:
		return asked + " and is not sent yet."
	case development.Running:
		text := what + " is running on " + place + ", but since when cannot be seen"
		if !c.Started.IsZero() {
			text = what + " is running on " + machine + " " + w.moment("since", c.Started)
		}
		if c.On == "mac" {
			text += ", unless the pool has paused it while the Mac is in use"
		}
		return text + "."
	case development.Waiting:
		text := what + " waits for a machine " + w.moment("since", c.Asked)
		if c.Why != "" {
			text += ": " + c.Why
		}
		return text + "."
	case development.Starting:
		return what + " is starting on " + place + "."
	case development.Ended:
		return what + " has ended, and its result is not collected yet."
	case development.Unknown:
		if !c.Started.IsZero() {
			asked += " and started " + w.moment("at", c.Started) + " on " + machine
		}
		return asked + ". How far it is now cannot be seen: " + c.Why + "."
	}
	return asked + ". The pool of machines has not confirmed yet that it was sent."
}

func (v *view) ordered(w *writer) {
	w.section("ORDERS THAT WAIT")
	w.failed("The orders", v.unread["orders"])
	for _, o := range v.orders.Orders {
		var text string
		switch o.Needs {
		case "":
			text = "Nothing is in its way. It is about to start."
			if !v.continued && !v.anybody() {
				text = "Nothing is in its way. It starts when production continues."
			}
		case work.NeedsTicket:
			text = fmt.Sprintf("Until the ticket %q is merged.", o.Name)
		case work.NeedsStage:
			text = fmt.Sprintf("Until the coordinator accepts the stage %q.", o.Name)
		case work.NeedsDesign:
			text = fmt.Sprintf("Until the manager releases the design of the stage %q.", o.Name)
		case work.NeedsImplementer:
			text = "Until an implementer is free."
			if v.orders.Slots != nil && v.orders.Taken < *v.orders.Slots {
				text += " Orders before it take the free places."
			}
		case work.NeedsNumber:
			text = "Until the manager says how many implementers may work at once."
		case work.NeedsNewOrder:
			text = "Until it fits again: the plan or design it was made from has changed or is on hold."
		case work.NeedsResume:
			text = "Until the manager ends the pause."
		case work.Confirm:
			text = fmt.Sprintf("Until the manager says whether it still fits: the design of the stage %q was released again.", o.Name)
		default:
			text = "It cannot start: " + plain(o.Detail)
		}
		if o.Correction {
			text += " It corrects a finding."
		}
		w.row(2, 21, o.Title, text)
	}
	if n := len(v.orders.Unordered); n > 0 {
		w.text(2, fmt.Sprintf("Planned tickets without an order yet: %d. The planner writes one when it is due.", n))
	}
}

func (v *view) found(w *writer) {
	w.section("OPEN FINDINGS")
	w.failed("The findings", v.unread["findings"])
	for _, f := range v.findings {
		decider := "The coordinator"
		if f.Decider == work.Manager {
			decider = "The manager"
		}
		var text string
		switch f.State {
		case work.FindingUndecided:
			text = "The coordinator has not decided about it yet."
		case work.FindingInvestigated:
			text = decider + " is having it investigated."
		case work.FindingReferred:
			text = "The manager has to decide about it."
		case work.CorrectionUnordered:
			text = "It is to be corrected. The coordinator has not ordered that yet."
		case work.CorrectionOrdered:
			text = fmt.Sprintf("Its correction is ordered: the ticket %q.", f.Correction)
		case work.CorrectionUnchecked:
			text = "Corrected and merged. The reviewer has to check that."
		case work.CorrectionUnresolved:
			text = "A correction was merged, but the reviewer says it is not enough. " + decider + " has to decide."
		case work.CorrectionWithdrawn:
			text = "Its correction was withdrawn. " + decider + " has to decide."
		default:
			text = f.State
		}
		w.row(2, 21, f.Stage.Stage, fmt.Sprintf("%s: %q", reviewName(f.Review), line(f.Condition)))
		w.row(2, 21, "", text)
	}
}

// because is the reason of a ticket that was not merged.
func because(failure string) string {
	switch failure {
	case "merge-conflict":
		return "it conflicts with other work"
	case "combined-check":
		return "a check failed once it was put together with the other work"
	case "refused":
		return "the merge queue refused it or could not check it"
	}
	return "of " + plain(failure)
}

func duty(d work.Duty) string {
	switch {
	case d.Kind == work.Architecture && d.About != "":
		return fmt.Sprintf("Works on the architecture of %q again", d.About)
	case d.Kind == work.Architecture:
		return "Works on the architecture"
	case d.Kind == work.Design && d.Decision != "":
		return fmt.Sprintf("Works on the design %q again", d.About)
	case d.Kind == work.Design:
		return fmt.Sprintf("Works on the design %q", d.About)
	case d.Kind == work.Planning:
		return fmt.Sprintf("Plans the tickets of %q", d.About)
	case d.Decision != "":
		return fmt.Sprintf("Checks the correction of a finding in %q", d.About)
	}
	return fmt.Sprintf("Reviews the stage %q", d.About)
}

func title(p work.Party) string {
	switch p.Role {
	case work.FunctionalQA:
		return "QA"
	case work.CodeReview:
		return "Code reviewer"
	}
	return strings.ToUpper(p.Role[:1]) + p.Role[1:]
}

func who(p work.Party) string {
	name := "the " + strings.Replace(strings.ToLower(title(p)), "qa", "QA", 1)
	if p.About != "" {
		name += fmt.Sprintf(" of %q", p.About)
	}
	return name
}

// An ID of a commit, record, session or run. In a path the first kinds are
// folders, and without them the path would lead nowhere.
var ids = regexp.MustCompile(`(/?)\b(?:[0-9a-f]{40}|[0-9a-f]{64})\b|\b\d{8}-\d{6}-[0-9a-f]{6}\b|\bdir-stage-[\w-]+|\brun-\d+\b`)

// plain is somebody else's text, in one line and without IDs.
func plain(text string) string {
	text = ids.ReplaceAllStringFunc(text, func(id string) string {
		if id[0] == '/' {
			return id
		}
		return "…"
	})
	return strings.TrimRight(line(text), ".")
}

const wide = 100

// writer lays the page out. A section that stays empty is left out.
type writer struct {
	strings.Builder
	now     time.Time
	heading string
}

func (w *writer) section(name string) { w.heading = name }

func (w *writer) line(text string) {
	if w.heading != "" {
		w.WriteString("\n" + w.heading + "\n")
		w.heading = ""
	}
	w.WriteString(strings.TrimRight(text, " ") + "\n")
}

func (w *writer) text(indent int, text string) { w.row(indent, 0, "", text) }

// row puts a name in a column and the text beside it, or below a long name.
func (w *writer) row(indent, column int, name, text string) {
	left := strings.Repeat(" ", indent)
	free := column - utf8.RuneCountInString(name)
	if column > 0 && free < 1 {
		w.line(left + name)
		name, free = "", column
	}
	line := left + name + strings.Repeat(" ", free)
	margin := strings.Repeat(" ", indent+column)
	empty := true
	for _, word := range strings.SplitAfter(text, " ") {
		if !empty && utf8.RuneCountInString(line+strings.TrimRight(word, " ")) > wide {
			w.line(line)
			line, empty = margin, true
		}
		line += word
		empty = empty && strings.TrimSpace(word) == ""
	}
	w.line(line)
}

func (w *writer) failed(what string, err error) {
	if err != nil {
		w.unread(what, err)
	}
}

func (w *writer) unread(what string, err error) {
	reason := plain(err.Error())
	var path *fs.PathError
	if errors.As(err, &path) && errors.Is(err, fs.ErrNotExist) {
		reason = path.Path + " is missing"
	}
	w.text(2, what+" could not be read: "+reason+".")
}

func (w *writer) at(recorded string) string    { return w.recorded("at", recorded) }
func (w *writer) since(recorded string) string { return w.recorded("since", recorded) }

func (w *writer) recorded(word, recorded string) string {
	t, err := time.Parse(time.RFC3339Nano, recorded)
	if err != nil {
		return word + " an unknown time"
	}
	return w.moment(word, t)
}

// moment is local. An earlier day gets its date.
func (w *writer) moment(word string, t time.Time) string {
	t = t.In(w.now.Location())
	if t.Format(time.DateOnly) == w.now.Format(time.DateOnly) {
		return word + " " + t.Format("15:04")
	}
	if word == "at" {
		word = "on"
	}
	return word + " " + t.Format("2 January, 15:04")
}
