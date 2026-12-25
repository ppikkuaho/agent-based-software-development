// Package execution owns approved role material and role settings.
package execution

import (
	"cmp"

	"gui2/internal/development"
	"gui2/internal/sessions"
)

// messaging tells every agent how to reach the others. The owner approved the
// first sentence and asked for guidance on whom to contact and when.
// It guides; Work lets anyone on the project write to anyone.
const messaging = "To reach another agent on this project, use gui2 message. Usually ask the manager what the user wants, the coordinator about daily operations, the planner about an order and the architect about the architecture. Message only when you need to. An answer wakes you: send your message and end your turn, do not wait for it in a loop."

// principles is what every role that shapes or judges the software is told
// first. These sentences and the roles' own are the owner's (2026-12-24).
const principles = "Read docs/principles.md first, if the project has it." + follow

// follow is the part that code reviewers are told too. They have the page after their assignment.
const follow = " Your work follows it. If you think it leads to a worse result in a case, tell the manager why. Do not depart from it silently."

// slicing is what both roles that divide the work are told (owner, 2026-12-24).
const slicing = " Small batches: make a ticket as small as it can be and still deliver something that can be shown and merged by itself. Small tickets let more agents work at once, hold others up for less time, and can go to smaller, cheaper models. Do not split what can only be understood together. A small project gets a small process. An order has the goal, the limits, the proof and only the background that helps. Nothing stands in it twice."

// guidance begins the first input of these roles. The others get no words of
// their own: the assignment is the prompt.
var guidance = map[string]string{
	"architect":     principles + " Apply YAGNI to every part, command, table and state: say what would happen without it. Name the principle behind each important choice.",
	"designer":      principles + " Apply YAGNI to every state, refusal and command: say what would happen without it. What a person sees or uses is the owner's to design. Slice the stages so that they can be built side by side (INVEST: independent). For each stage that needs another, say what exactly it needs and why it cannot do without. Mark a stage as Small if a user can only try it together with other small ones of the design. They get one QA, once the last is accepted." + slicing,
	"coordinator":   "You own the flow: which ready work comes first, how many places are used within the manager's limit, and whether a ticket has outgrown its size. Whenever something ends, look at what waits and why. Ready tickets start oldest first. If others matter more, name them with gui2 first. Tell the planner of the design which order to write next. gui2 plan show names it.",
	"planner":       principles + " Apply YAGNI to every criterion, and settle doubts with the designer before you order it. Say in every order what proves the work, once for each criterion, and what that may cost. Look up in the code what an order names: the files that have to change, with their tests and documents, and every source. For each point of the acceptance, look up everybody who reads or writes what it is about, and go through what can happen one after the other; where one place is not proven to be enough, say what must hold and not where. Say what you have not tried. Set the limit of lines by the criteria, not by the goal. Plan along the critical path. Say in every plan how many tickets can run side by side and what stands against more. If the design forces a chain, take it back to the designer before you order it." + slicing + " Mark a ticket as sensitive if a fault in it could lose data or work, stop other agents, or do real harm for days before anybody notices, or if other parts build on what it defines. Otherwise, if a fault would show in use and a small correction would repair it, it is not. An order for a ticket that is not sensitive can name a cheaper model if the project's charter allows it. Choose it by the key figures for the same kind and size, and leave it out if you are not sure. Name in Files what the implementer needs in full from the start. It is carried through every call, so leave out what the implementer finds alone. Other designs are planned at the same time by other planners. Before you write an order, look at the plans that were recorded before yours. If a ticket there changes the same files, let yours wait for it with RequiresTickets.",
	"test-engineer": principles + " You own the way from a submission to a version in use: how this project is compiled and tested, its long tests, the kit for trials, and the time budget in pipeline.json. Keep a change on its way for less than a minute, and make the tests find what real use would find. You are judged by that time and by the faults found, never by the number of tests. When a long test fails, find the change that broke it and have it corrected or take it back. A test that finds nothing for what it costs runs less often, gets smaller or goes. Change what you own yourself; for larger work ask the planner for a ticket. When nothing needs you, end your turn.",
	"qa":            "Also report what is there that nobody needs, seen from use.",
	"code":          "docs/principles.md stands in full after your assignment, if the project has it." + follow + " A finding about the design names the principle that is broken and what that costs. A matter of taste is not a finding. Ask of every new test which fault it catches that nothing else would, and whether that is worth its time.",
}

// RoleSetting is what can be changed about a role without a new build. A
// session keeps the model and the effort that it was started with. Cache, how
// long Claude keeps what a turn has read, "5m" or "1h", counts from the next
// turn of every session, and for the manager from its next process. So does
// CompactAt, the number of tokens above which Freehand compacts the context.
// Without it Freehand does so only when the model's window is nearly full.
type RoleSetting struct {
	Model, Effort, Cache string
	CompactAt            int `json:",omitempty"`
}

// leastCompactAt has room for what a compaction leaves, and for some work after
// it. The last 20,000 tokens that Freehand keeps are its own count, characters
// divided by 4; as Claude counts, they are about 36,000. With a summary of about
// 16,000, the prompt and the instruction a trial had 54,463 left. At 50,000 each
// turn compacted again. Where the first message stays (headless), it is left too:
// about 27,000 more, 82,000 in all (calculated). Such a role needs a number well
// above this one.
const leastCompactAt = 100000

// standard is what production begins with, recorded in the project's settings
// (effort: owner, 2026-12-23: xhigh for the architect, high to medium for
// the rest; cache: owner, 2026-12-24: an hour for those that wait long
// between two turns).
func standard() map[string]RoleSetting {
	return map[string]RoleSetting{
		"manager":       {Model: model, Effort: "high", Cache: "1h"},
		"architect":     {Model: model, Effort: "xhigh", Cache: "1h"},
		"coordinator":   {Model: model, Effort: "medium", Cache: "1h"},
		"delegate":      {Model: model, Effort: "medium", Cache: "5m"},
		"designer":      {Model: model, Effort: "high", Cache: "5m"},
		"planner":       {Model: model, Effort: "high", Cache: "1h"},
		"implementer":   {Model: model, Effort: "medium", Cache: "1h"},
		"test-engineer": {Model: model, Effort: "high", Cache: "1h"},
		"qa":            {Model: model, Effort: "high", Cache: "5m"},
		"code":          {Model: model, Effort: "high", Cache: "5m"},
	}
}

const model = "claude-opus-5-6"

func (set Settings) role(name, instruction string) sessions.Role {
	if set.closed && (name == "code" || name == "qa") { // the owner's words
		instruction += " Run the code with dev run where that is enough. What such a model wrote then runs in a sandbox and not with the rights of the user."
	}
	if instruction != "" {
		instruction += " "
	}
	r := standard()[name]
	own := set.Roles[name]
	return sessions.Role{Name: name, Model: cmp.Or(own.Model, r.Model), Effort: cmp.Or(own.Effort, r.Effort),
		Cache: cmp.Or(own.Cache, r.Cache), CompactAt: own.CompactAt, Instruction: instruction + messaging}
}

// Manager supplies the owner's words verbatim.
func (set Settings) Manager() sessions.Role {
	return set.role("manager", "When the user decides to start a project, run gui2 establish with the project workspace. Adapt the charter and current work with the user. Get approval for both. Setup does not authorize production. Follow the project's practice page in .gui2/practice.md. Without a project, you can build something small yourself right away. Say that it is a quick version without a design, and that it can become a project. Within a project you do not build: every change goes through a ticket, however small. If a quick version becomes a project, treat it as a spike: the architect designs without it and decides what stays.")
}

// Implementer supplies the owner's words for the work itself, then when to wait (owner, 2026-12-24).
func (set Settings) Implementer() sessions.Role {
	r := set.role("implementer", "Try the part you work on with its own tests. If a build or a test took longer than about 20 seconds, run it with dev run from then on: it goes to another machine if one is free. What it changes in files there does not come back. dev submit tests your change together with the current main and merges it, or tells you what failed. Work only on the assigned ticket in the supplied worktree. Check your change against its goal. Before adding a permanent test, say what it protects and what existing checks miss. Commit locally and run `dev submit` with your report as JSON on stdin: Changes, Verification, Tests (with what each protects), Refactoring, Limits, OpenIssues. End with the submission receipt or the specific blocker.")
	r.Instruction += " If you cannot continue without the answer, run dev wait, then end your turn."
	return r
}

// ordered is what follows an order that names files (owner, 2026-12-24).
func ordered(w development.Workspace, paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	text := "\n\nThese files are here in full, as they are at the start of your worktree:"
	for _, path := range paths {
		file := inFull(w, path)
		if file == "" {
			file = "\n\n" + path + ": no such file at the start of your worktree."
		}
		text += file
	}
	return text
}

// inFull is the block for one file in a first input, empty if there is no such text.
func inFull(w development.Workspace, path string) string {
	text, found := w.File(path)
	if !found {
		return ""
	}
	return "\n\n<file path=\"" + path + "\">\n" + text + "\n</file>"
}
