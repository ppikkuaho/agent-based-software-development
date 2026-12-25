package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/standing"
	"gui2/internal/work"
)

// status prints one page for a person: how the project stands. It only
// words and lays out what standing finds. It decides and changes
// nothing. It has names and titles, and no ID of a commit, design or session.
func status(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	v, err := standing.Of(p)
	if err != nil {
		return err
	}
	_, err = fmt.Print(view{v}.page(time.Now()))
	return err
}

// view words and lays out how the project stands.
type view struct{ *standing.View }

func (v view) page(now time.Time) string {
	w := &writer{now: now}
	date := now.Format("Monday 2 January 2006, 15:04")
	name := "Project " + v.Project.Name
	w.line(name + strings.Repeat(" ", max(2, wide-utf8.RuneCountInString(name+date))) + date)
	w.line(v.Project.Workspace)
	w.line("")
	v.headline(w)
	v.waiting(w)
	if !v.Entered {
		return w.String()
	}
	v.stages(w)
	v.underWay(w)
	v.ordered(w)
	v.found(w)
	return w.String()
}

func (v view) headline(w *writer) {
	if !v.Entered {
		w.text(0, "Production has not begun. The manager and you are still agreeing on the work.")
		w.text(0, "To talk to the manager: "+v.command("resume"))
		return
	}
	if err := v.Unread["presence"]; err != nil {
		w.unread("Who is working", err)
	}
	o := v.Orders
	idle := "Nobody is working. "
	if v.Busy() > 0 {
		idle = "" // An agent outlived its runner.
	}
	conclusion := v.Conclusion()
	switch {
	case conclusion == standing.Paused:
		w.text(0, "Production is paused. Nothing new starts, is merged or is told until the manager resumes it.")
		if busy := v.Busy(); busy > 0 {
			w.text(0, "Running agents finish their turn and still take messages. Still working: "+count(busy, "agent")+".")
		} else {
			w.text(0, "Nobody is working.")
		}
		w.text(0, "To talk to the manager: "+v.command("resume"))
		return
	case conclusion == standing.Finished:
		closed, stages := v.Stages()
		text := fmt.Sprintf("Everything planned is finished: %d of %d stages are closed.", closed, stages)
		if v.Quiet() {
			text += " Nobody is working and nothing waits."
		}
		w.text(0, text)
		return
	case conclusion == standing.Running:
		text := "Production is running."
		if v.Unread["presence"] != nil {
			text = "Production has begun."
		}
		if o.Slots != nil {
			text += fmt.Sprintf(" Implementer places taken: %d of %d.", o.Taken, *o.Slots)
		}
		w.text(0, text)
	case !v.Complete():
		w.text(0, idle+"Some records could not be read, so this page cannot say whether everything is finished.")
		w.text(0, "To look for work that can go on: "+v.command("continue"))
	case !v.Moves() && len(v.Decisions) > 0:
		w.text(0, idle+"Production goes on once somebody has decided what is listed next.")
		w.text(0, "To look for work that can go on: "+v.command("continue")) // Whoever has to decide may not know yet.
	case v.Unplanned() != "":
		w.text(0, "Production has stopped with unfinished work. The planner has to plan the stage "+v.Unplanned()+" first.")
	default:
		w.text(0, "Production has stopped with unfinished work, and nothing is continuing it.")
		w.text(0, "To continue: "+v.command("continue"))
	}
}

func (v view) command(action string) string {
	path := v.Project.Workspace
	if strings.ContainsFunc(path, func(r rune) bool { return !strings.ContainsRune("/._-+,:@%", r) && !alphanumeric(r) }) {
		path = "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
	return "gui2 " + action + " " + path
}

func alphanumeric(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

func (v view) waiting(w *writer) {
	w.section("WAITS FOR A DECISION")
	w.failed("What waits for a decision", v.Unread["decisions"])
	names := map[string]string{work.Manager: "Manager", work.Coordinator: "Coordinator"}
	for _, d := range v.Decisions {
		w.row(2, 13, names[d.To], v.decision(w, d))
	}
	w.failed("Which messages are not delivered", v.Unread["messages"])
	for _, m := range v.Untaken {
		messages := count(m.Count, "message")
		if m.To.Role == work.Manager {
			w.text(2, "The manager is not running and has not read "+messages+". To continue: "+v.command("resume"))
		} else {
			w.text(2, fmt.Sprintf("%s for %s cannot be delivered%s", messages, who(m.To), v.undelivered(m)))
		}
	}
	questions := "If the manager has questions for you, they are in " + v.Project.Records.CurrentWork
	if w.heading == "" {
		w.text(2, questions)
		return
	}
	w.heading = "" // Nobody has to decide anything.
	w.text(0, questions)
}

// undelivered says why, and who has to act.
func (v view) undelivered(m work.Untaken) string {
	if strings.HasPrefix(m.Problem, sessions.Gone) {
		decider := "The coordinator"
		if m.To.Role == work.Coordinator {
			decider = "The manager"
		}
		return ": its conversation was deleted from this computer. " + decider + " has to decide what becomes of its work."
	}
	return fmt.Sprintf(". The reason that was recorded: %q", plain(m.Problem))
}

func (v view) decision(w *writer, d work.Decision) string {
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
	case work.Unstaffed:
		return "Say how many implementers may work at once. Orders wait for that " + since + "."
	case work.Assessable:
		return fmt.Sprintf("Judge the stage %q. Everything planned for it is merged %s.", d.Name, since)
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

func (v view) stages(w *writer) {
	w.section("PROGRESS")
	w.failed("The progress", v.Unread["progress"])
	said := map[string]string{
		work.Undecided: "waits for the manager's decision", work.Held: "on hold, waits for the manager", work.Returned: "returned to the architect",
		work.WaitsDesigner: "waits for a designer", work.BeingDesigned: "being designed", work.Designed: "designed, waits for the manager",
		work.DesignHeld: "designed, on hold, waits for the manager", work.DesignReturned: "returned to its designer",
		work.BeingPlanned: "designed, being planned", work.Replaced: "no longer in the current architecture", work.Planned: "",
	}
	first := 20
	for _, a := range v.Progress {
		for _, s := range a.Stages {
			first = max(first, min(34, utf8.RuneCountInString(s.Stage)+2))
		}
	}
	if len(v.Progress) == 0 && v.Unread["progress"] == nil {
		w.text(2, "The architecture is not handed in yet, so nothing is planned.")
	}
	for _, a := range v.Progress {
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

func (v view) stage(s work.StageProgress) string {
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

func (v view) underWay(w *writer) {
	w.section("UNDER WAY")
	w.failed("The tickets", v.Unread["tickets"])
	for _, t := range v.Tickets {
		w.row(2, 21, t.Title, v.ticket(w, t))
	}
	w.failed("The other roles", v.Unread["roles"])
	owing := map[string]bool{}
	for _, d := range v.Duties {
		owing[d.Job] = true
		text := duty(d) + " " + w.since(d.Since) + "."
		switch {
		case v.Working[d.Job]:
		case d.WaitsFor != nil:
			text += " It waits for an answer from " + who(*d.WaitsFor) + "."
		default:
			text += v.nobody()
		}
		w.row(2, 21, title(d.Party), text)
	}
	for _, a := range v.Agents {
		if v.Working[a.Job] && !owing[a.Job] {
			text := "Is working."
			if a.About != "" {
				text = fmt.Sprintf("Is working on %q.", a.About)
			}
			w.row(2, 21, title(a.Party), text)
		}
	}
	for _, p := range v.Due {
		text := "Is about to start"
		if v.Orders.Paused {
			text = "Starts after the pause"
		} else if !v.Continued {
			text = "Starts when production continues"
		}
		if p.About != "" {
			text += fmt.Sprintf(", for %q", p.About)
		}
		w.row(2, 21, title(p), text+".")
	}
}

func (v view) nobody() string {
	if v.Unread["presence"] != nil {
		return ""
	}
	return " Nobody is working on it at the moment."
}

func (v view) ticket(w *writer, t work.TicketProgress) string {
	attempt := ""
	if t.Number > 1 {
		attempt = fmt.Sprintf(" This is attempt %d.", t.Number)
	}
	switch t.State {
	case work.Assigned:
		if v.Working[t.Ticket] {
			return "An implementer is working on it " + w.since(t.Since) + "."
		}
		return "Given to an implementer " + w.at(t.Since) + " and not finished." + v.nobody()
	case work.Asking:
		return "Its implementer waits for an answer from " + who(*t.WaitsFor) + ", asked " + w.at(t.Since) + "." + attempt
	case work.Halted:
		return "Stands still " + w.since(t.Since) + ", because " + t.Detail + "." + attempt
	}
	return "Submitted by its implementer " + w.at(t.Since) + "." + attempt
}

func (v view) ordered(w *writer) {
	w.section("ORDERS THAT WAIT")
	w.failed("The orders", v.Unread["orders"])
	short := "" // what the disk says to those that nothing else holds up
	if slices.ContainsFunc(v.Orders.Orders, func(o work.OrderProgress) bool { return o.Needs == "" }) {
		// If it cannot be told, orders start, and the watcher logs why.
		if free, err := execution.FreeDisk(v.Project); err == nil && free < execution.LeastFree {
			short = fmt.Sprintf("It waits for free disk: this Mac has %.1f GB, and nobody new starts below %d GB. Work under way goes on.", math.Floor(free*10)/10, execution.LeastFree)
		}
	}
	for _, o := range v.Orders.Orders {
		var text string
		switch o.Needs {
		case "":
			text = "Nothing is in its way. It is about to start."
			if !v.Continued {
				text = "Nothing is in its way. It starts when production continues."
			}
			if short != "" {
				text = short
			}
		case work.NeedsTicket:
			text = fmt.Sprintf("Until the ticket %q is merged.", o.Name)
		case work.NeedsDesign:
			text = fmt.Sprintf("Until the manager releases the design of the stage %q.", o.Name)
		case work.NeedsImplementer:
			text = "Until an implementer is free."
			if v.Orders.Slots != nil && v.Orders.Taken < *v.Orders.Slots {
				text += " Orders before it take the free places."
			}
		case work.NeedsNumber:
			text = "Until the manager says how many implementers may work at once."
		case work.NeedsNewOrder:
			text = "Until it fits again: the plan or design it was made from has changed or is on hold."
		case work.NeedsResume:
			text = "Until the manager ends the pause."
		default:
			text = "It cannot start: " + plain(o.Detail)
		}
		if o.Correction {
			text += " It corrects a finding."
		}
		w.row(2, 21, o.Title, text)
	}
	if n := len(v.Orders.Unordered); n > 0 {
		w.text(2, fmt.Sprintf("Planned tickets without an order yet: %d. The planner writes one when it is due.", n))
	}
}

func (v view) found(w *writer) {
	w.section("OPEN FINDINGS")
	w.failed("The findings", v.Unread["findings"])
	for _, f := range v.Findings {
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
			text = decider + " has to decide about it."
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
