package commands_test

import (
	"testing"

	"core/agents"
	"core/commands"
	"core/documents"
	"core/machines"
	"core/mergequeue"
	"core/number"
	"core/storage"
	"core/tracker"
)

// anyAgent knows every agent and lets each hear all.
type anyAgent struct{ agents.Door }

func (anyAgent) Look(*storage.Act, string) (agents.Report, bool) {
	return agents.Report{Project: "/some/project.git"}, true
}

func (anyAgent) Tell(_ *storage.Act, _, who, _ string) string { return who }

type noChanges struct{ mergequeue.Door }

func (noChanges) Look(*storage.Act, number.N) (mergequeue.Report, bool) {
	return mergequeue.Report{}, false
}

// badRun has one run, 41, and it is bad.
type badRun struct{ machines.Door }

func (badRun) Look(_ *storage.Act, n number.N) (machines.Report, bool) {
	return machines.Report{State: number.State{Is: number.Bad, Why: "exit 1"}}, n == 41
}

// No work stands still unnoticed: a pass that would wait for a bad number says so
// and leaves the item as it is, also when it is to go to the caller himself.
func TestPassAfterABadNumberDoesNothing(t *testing.T) {
	p := newProgram(t, func(string) commands.Parts {
		p := commands.Parts{Agents: anyAgent{}, Queue: noChanges{}, Machines: badRun{},
			Documents: documents.New(nil, func(string) string { return "" })}
		p.Tracker = tracker.New(nil, p.Agents, p.Documents,
			func(a *storage.Act, n number.N) (number.State, bool) {
				if item, ok := p.Tracker.Look(a, n); ok {
					return item.State, true
				}
				run, ok := p.Machines.Look(a, n)
				return run.State, ok
			}, func(string) int { return 8 }, nil)
		return p
	})
	p.start(t)
	t.Setenv("CORE_AGENT", "planner-1")
	if a := receive(t, p.call("the order", "open", "builder-1")); a != (answer{"1\n", 0}) {
		t.Fatalf("open gave %+v", a)
	}
	t.Setenv("CORE_AGENT", "builder-1")
	before := receive(t, p.call("", "read", "1"))
	for _, to := range []string{"done", "reviewer-1", "builder-1"} {
		if a := receive(t, p.call("report", "pass", "1", to, "after", "41")); a != (answer{"Nothing was passed: 41 is bad (exit 1)\n", 1}) {
			t.Errorf("the pass to %s gave %+v", to, a)
		}
		if after := receive(t, p.call("", "read", "1")); after != before {
			t.Errorf("the pass to %s changed %+v to %+v", to, before, after)
		}
	}
	if a := receive(t, p.call("look at it", "wake", "after", "41")); a != (answer{"Nothing was done: 41 is bad (exit 1)\n", 1}) {
		t.Errorf("the wake gave %+v", a)
	}
	t.Setenv("CORE_AGENT", "builder-2")
	if a := receive(t, p.call("report", "pass", "1", "done")); a != (answer{"Nothing was passed: 1 is with builder-1\n", 1}) {
		t.Errorf("the pass by somebody else gave %+v", a)
	}
	if a := receive(t, p.call("new text", "change", "1")); a != (answer{"Nothing was changed: 1 is with builder-1\n", 1}) {
		t.Errorf("the change by somebody else gave %+v", a)
	}
}
