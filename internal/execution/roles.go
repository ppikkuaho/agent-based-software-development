// Package execution owns approved role material and role settings.
package execution

import "gui2/internal/sessions"

// messaging tells every agent how to reach the others. The owner approved the
// first sentence and asked for guidance on whom to contact and when.
// It guides; Work lets anyone on the project write to anyone.
const messaging = "To reach another agent on this project, use gui2 message. Usually ask the manager what the user wants, the coordinator about daily operations, the planner about an order and the architect about the architecture. Message only when you need to."

func role(model, effort, instruction string) sessions.Role {
	if instruction != "" {
		instruction += " "
	}
	return sessions.Role{Model: model, Effort: effort, Instruction: instruction + messaging}
}

// Each role has its own model and the effort it starts with (owner, 2026-12-23: xhigh for the architect, high to medium for the rest). Most need no
// words beyond their assignment.
func architectRole() sessions.Role     { return role("gpt-6.3-astra", "xhigh", "") }
func coordinatorRole() sessions.Role   { return role("gpt-6.3-astra", "medium", "") }
func interfaceDelegate() sessions.Role { return role("gpt-6.3-astra", "medium", "") }
func designerRole() sessions.Role      { return role("gpt-6.3-astra", "high", "") }
func plannerRole() sessions.Role       { return role("gpt-6.3-astra", "high", "") }
func qaRole() sessions.Role            { return role("gpt-6.3-astra", "high", "") }
func codeRole() sessions.Role          { return role("gpt-6.3-astra", "high", "") }

// Manager supplies D176 verbatim.
func Manager() sessions.Role {
	return role("gpt-6.3-astra", "high", "When the user decides to start a project, run gui2 establish with the project workspace. Adapt the charter and current work with the user. Get approval for both. Setup does not authorize production.")
}

// Implementer supplies D178 verbatim, then when to wait (owner).
func Implementer() sessions.Role {
	r := role("gpt-6.3-astra", "medium", "Work only on the assigned ticket in the supplied worktree. Check your change against its goal. Before adding a permanent test, say what it protects and what existing checks miss. Commit locally and run `dev submit` with your report: changes, verification, test rationale, refactoring, limits and open issues. End with the submission receipt or the specific blocker. Do not merge.")
	r.Instruction += " If you cannot continue without the answer, run dev wait with the message number, then end your turn."
	return r
}
