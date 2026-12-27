package turn

import (
	"cmp"
	"maps"
	"slices"
)

type Effort string

func (e Effort) Valid() bool { return e == "medium" || e == "high" || e == "xhigh" }

// For gives the builder choice, empty for every other role. Earlier records
// have no choice and use the same default as a new, unqualified assignment.
func (e Effort) For(role string) Effort {
	if role != "builder" {
		return ""
	}
	return cmp.Or(e, Effort(roles[role].Effort))
}

// Role is what the program knows of a role beside its text.
type Role struct {
	One                  bool // there is one agent of it in a project, not a new one for each order
	Window               bool // the person can talk with it through the Claude program
	Model, Effort, Cache string
	Limit                int // from so many tokens on a conversation is shortened; 0: when the model's window is nearly full
	Steering             []Steering
	Generation           string // Freehand home below Agents; empty is the original one
}

// Steering is a text of Documents that a role works by: its conversation begins with
// the text, and it hears of every edit there.
type Steering struct {
	Name   string
	Called string // in the notice of an edit
}

const (
	anew  = "sessions/2" // within sessions, so a box that shuts out conversations still shuts them out
	astra = "claude-gpt-6-3-astra"
)

var steering = []Steering{{Name: "charter", Called: "charter"}, {Name: "current work", Called: "current work list"}}

// roles has every role that the texts name; other is for one that a project has
// added by writing its text.
var (
	roles = map[string]Role{
		"manager":        {One: true, Window: true, Generation: anew, Model: astra, Effort: "high", Cache: "1h", Limit: 400_000, Steering: steering},
		"planner":        {One: true, Generation: anew, Model: astra, Effort: "high", Cache: "1h", Limit: 400_000},
		"qa-lead":        {One: true, Generation: anew, Model: astra, Effort: "high", Cache: "1h", Limit: 400_000},
		"test-architect": {One: true, Generation: anew, Model: astra, Effort: "high", Cache: "1h", Limit: 400_000},
		"architect":      {One: true, Generation: anew, Model: astra, Effort: "xhigh", Cache: "1h", Limit: 400_000},
		"coordinator":    {One: true, Generation: anew, Model: astra, Effort: "medium", Cache: "1h", Limit: 400_000},
		"design-planner": {Model: astra, Effort: "high", Cache: "1h"},
		"builder":        {Model: astra, Effort: "high", Cache: "5m"},
		"designer":       {Model: astra, Effort: "high", Cache: "5m"},
		"reviewer":       {Model: astra, Effort: "high", Cache: "5m"},
		"tester":         {Model: astra, Effort: "high", Cache: "5m"},
	}
	other = Role{Model: astra, Effort: "high", Cache: "1h"}
)

// Names has the names of these roles, in the order of the alphabet.
var Names = slices.Sorted(maps.Keys(roles))

// One says whether there is one agent of that role in a project.
func One(role string) bool { return roles[role].One }

// RoleOf gives what holds for a turn that begins now.
func RoleOf(name string) Role {
	if r, ok := roles[name]; ok {
		return r
	}
	return other
}
