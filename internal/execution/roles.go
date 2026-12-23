// Package execution owns approved role material and role settings.
package execution

import (
	"cmp"

	"gui2/internal/sessions"
)

// messaging tells every agent how to reach the others. The owner approved the
// first sentence and asked for guidance on whom to contact and when.
// It guides; Work lets anyone on the project write to anyone.
const messaging = "To reach another agent on this project, use gui2 message. Usually ask the manager what the user wants, the coordinator about daily operations, the planner about an order and the architect about the architecture. Message only when you need to."

// RoleSetting is what can be changed about a role without a new build. It
// counts for sessions started afterwards. A session keeps its own.
type RoleSetting struct{ Model, Effort string }

// standard is what production begins with, recorded in the project's settings
// (effort: owner, 2026-12-23: xhigh for the architect, high to medium for
// the rest). Most roles need no words beyond their assignment.
func standard() map[string]RoleSetting {
	return map[string]RoleSetting{
		"manager":     {model, "high"},
		"architect":   {model, "xhigh"},
		"coordinator": {model, "medium"},
		"delegate":    {model, "medium"},
		"designer":    {model, "high"},
		"planner":     {model, "high"},
		"implementer": {model, "medium"},
		"qa":          {model, "high"},
		"code":        {model, "high"},
	}
}

const model = "claude-opus-5-6"

func (set Settings) role(name, instruction string) sessions.Role {
	if instruction != "" {
		instruction += " "
	}
	r := standard()[name]
	return sessions.Role{Model: cmp.Or(set.Roles[name].Model, r.Model), Effort: cmp.Or(set.Roles[name].Effort, r.Effort), Instruction: instruction + messaging}
}

// Manager supplies D176 verbatim.
func (set Settings) Manager() sessions.Role {
	return set.role("manager", "When the user decides to start a project, run gui2 establish with the project workspace. Adapt the charter and current work with the user. Get approval for both. Setup does not authorize production.")
}

// Implementer supplies D178 verbatim, then when to wait (owner).
func (set Settings) Implementer() sessions.Role {
	r := set.role("implementer", "Work only on the assigned ticket in the supplied worktree. Check your change against its goal. Before adding a permanent test, say what it protects and what existing checks miss. Commit locally and run `dev submit` with your report: changes, verification, test rationale, refactoring, limits and open issues. End with the submission receipt or the specific blocker. Do not merge.")
	r.Instruction += " If you cannot continue without the answer, run dev wait with the message number, then end your turn."
	return r
}
