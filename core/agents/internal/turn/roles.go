package turn

import (
	"maps"
	"slices"
)

// Role is what the program knows of a role beside its text.
type Role struct {
	One                  bool // there is one agent of it in a project, not a new one for each order
	Window               bool // the person can talk with it; with Claude only, until talk.py asks makers.py
	Model, Effort, Cache string
	Limit                int // from so many tokens on a conversation is shortened; 0: when the model's window is nearly full
}

const opus = "claude-opus-5-6"

// roles has every role that the texts name; other is for one that a project has
// added by writing its text.
var (
	roles = map[string]Role{
		"manager":        {true, true, opus, "high", "1h", 400_000},
		"planner":        {true, false, opus, "high", "1h", 400_000},
		"qa-lead":        {true, false, opus, "high", "1h", 400_000},
		"test-architect": {true, false, opus, "high", "1h", 400_000},
		"architect":      {true, false, opus, "xhigh", "1h", 400_000},
		"coordinator":    {true, false, opus, "medium", "1h", 400_000},
		"design-planner": {false, false, opus, "high", "1h", 0},
		"builder":        {false, false, opus, "medium", "5m", 0},
		"designer":       {false, false, opus, "high", "5m", 0},
		"reviewer":       {false, false, opus, "high", "5m", 0},
		"tester":         {false, false, opus, "high", "5m", 0},
	}
	other = Role{false, false, opus, "high", "1h", 0}
)

// Names has the names of these roles, in the order of the alphabet.
var Names = slices.Sorted(maps.Keys(roles))

// One says whether there is one agent of that role in a project.
func One(role string) bool { return roles[role].One }

// Role gives what holds for a turn that begins now.
func (Turns) Role(name string) Role {
	if r, ok := roles[name]; ok {
		return r
	}
	return other
}
