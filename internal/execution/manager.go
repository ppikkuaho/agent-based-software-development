// Package execution owns approved role material and role settings.
package execution

import "gui2/internal/sessions"

// Manager supplies D176 verbatim. Routing is independent of the instruction.
func Manager() sessions.Role {
	return sessions.Role{
		Model:       "gpt-6.3-astra",
		Instruction: "When the user decides to start a project, run gui2 establish with the project workspace. Adapt the charter and current work with the user. Get approval for both. Setup does not authorize production.",
	}
}
