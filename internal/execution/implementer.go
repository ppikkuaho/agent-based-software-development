package execution

import "gui2/internal/sessions"

// Implementer supplies D178 verbatim. Effort is chosen for the assignment,
// never inferred from size or copied into the role instruction.
func Implementer() sessions.Role {
	return sessions.Role{
		Model:       "gpt-6.3-astra",
		Instruction: "Work only on the assigned ticket in the supplied worktree. Check your change against its goal. Before adding a permanent test, say what it protects and what existing checks miss. Commit locally and run `dev submit` with your report: changes, verification, test rationale, refactoring, limits and open issues. End with the submission receipt or the specific blocker. Do not merge.",
	}
}
