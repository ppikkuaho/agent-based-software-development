package work_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func TestRecordedPlanIsNotAnOrder(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first := work.PlannedTicket{Ticket: "load", Stage: "read", Title: "Load", Description: "Read stored text", Size: "small"}
	second := work.PlannedTicket{Ticket: "view", Stage: "read", Title: "Show", Description: "Show all lines", Size: "medium", Requires: []string{"load"}}
	plan := work.ImplementationPlan{PlanningRequest: read, Sequence: "load then view", Verification: "load fixture; view it on main", Alignment: "both reader requirements checked", Tickets: []work.PlannedTicket{first, second}}
	if _, err = s.RecordPlan(planner, plan); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	must(s.AttachInitial(r, planner))
	if _, err = s.RecordPlan(p.Manager, plan); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	bad := plan
	bad.PlanningRequest = edit
	if _, err = s.RecordPlan(planner, bad); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*work.ImplementationPlan){
		"no coverage":          func(p *work.ImplementationPlan) { p.Tickets = nil },
		"outside scope":        func(p *work.ImplementationPlan) { p.Tickets[0].Stage = "edit" },
		"collision":            func(p *work.ImplementationPlan) { p.Tickets[1].Ticket = "load" },
		"cycle":                func(p *work.ImplementationPlan) { p.Tickets[0].Requires = []string{"view"} },
		"missing prerequisite": func(p *work.ImplementationPlan) { p.Tickets[1].Requires = []string{"missing"} },
	} {
		bad = plan
		bad.Tickets = []work.PlannedTicket{first, second}
		change(&bad)
		if _, err = s.RecordPlan(planner, bad); err == nil {
			t.Fatal(name)
		}
	}
	inv, err := work.Inspect(p)
	must(err)
	if inv.PlannerAssignments[0].Plan != nil {
		t.Fatal("invalid plan survived")
	}
	must(s.Pause(p.Manager, true))
	original, err := s.RecordPlan(planner, plan)
	must(err)
	must(s.Pause(p.Manager, false))
	other, err := work.Open(p)
	must(err)
	defer other.Close()
	next := plan
	next.Verification = "also verify CRLF"
	if _, err = other.RecordPlan(planner, next); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	next.Previous = original.Revision
	revised, err := other.RecordPlan(planner, next)
	must(err)
	replay, err := s.RecordPlan(planner, plan)
	must(err)
	if replay != original {
		t.Fatal(replay)
	}
	inv, err = work.Inspect(p)
	must(err)
	if *inv.PlannerAssignments[0].Plan != revised || inv.Slots != nil || len(inv.Attempts) != 0 {
		t.Fatal(inv)
	}
	if _, err = s.Take("load", read.Output); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
}

// Protects planning after a design has come back smaller. In a real run the new
// version left out a stage that was finished, and no plan at all could be
// recorded any more, because orders required tickets of the old plan. That also
// holds for work under way, which goes on once the new version is released. Its
// name cannot be planned again: the new stage would wait for it forever.
func TestPlanNeedNotRepeatWhatIsOnMain(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture allowance", 2))
	old := f.plan(f.read, "read", "", "T", "done T", "kept T")
	for _, ticket := range []string{"T", "done"} {
		f.land(f.start(ticket, f.order(old, ticket)).Attempt)
	}
	kept := f.start("kept", f.order(old, "kept"))

	returned := f.review(f.read, f.read.Release, "return")
	f.must(f.s.ReturnDesign(returned))
	raw, err := f.p.Revision(f.read.Output)
	f.must(err)
	var design work.FunctionalDesign
	f.must(json.Unmarshal([]byte(raw), &design))
	design.Design = "smaller"
	fixed, err := f.s.OfferFunctional(project.Session{Home: f.p.Manager.Home, ID: "designer"}, design)
	f.must(err)
	next := work.PlanningRequest{Job: fixed.PlanningJob, Output: fixed.Output}
	if err = f.s.MayRun(kept.Attempt); !errors.Is(err, work.ErrHalted) {
		t.Fatal("went on before the new version was released", err)
	}
	next.Release = f.review(next, "", "release")
	f.must(f.s.MayRun(kept.Attempt))
	f.must(f.s.AssignPlanning(work.Planner, next))
	for _, id := range []string{"done", "kept"} {
		reused := work.ImplementationPlan{PlanningRequest: next, Sequence: "again", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: id, Stage: "read", Title: id, Description: id, Size: "small"}}}
		if _, err = f.s.RecordPlan(f.planner, reused); err == nil {
			t.Fatal("reused", id)
		}
	}
	f.plan(next, "read", "", "rest")
}

// An order can close a cycle that no plan has: it says which of two stages of
// the same name it needs. Its start does not look for cycles any more, so this
// is the only place that refuses one; both tickets would wait for good.
func TestOrderCannotCloseACycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "test", filepath.Join(home, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := work.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	stage := func(name string, requires ...string) work.FunctionalStage {
		return work.FunctionalStage{Stage: name, Criteria: "c", Requires: requires}
	}
	o := worktest.Offer(t, p, s, stage("read"))
	first := worktest.Released(t, p, s, o.Output)
	second := o.Another(t, p, s, "second", stage("read", "edit"))
	third := o.Another(t, p, s, "third", stage("edit", "read"))
	f := production{t: t, p: p, s: s, planner: worktest.Plan(t, p, s, work.Planner, first)}
	f.plan(first, "read", "", "R1")
	f.must(s.AssignPlanning(work.Planner, second))
	f.plan(second, "read", "", "R2")
	f.must(s.AssignPlanning(work.Planner, third))
	d := work.TicketDetail{Ticket: "E", Plans: []string{f.plan(third, "edit", "", "E")}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	d.RequiresStages = []work.StageRef{{Stage: "read", Revision: second.Output}} // R2 waits for E already.
	if _, err := s.Detail(f.planner, d); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal("an order that closes a cycle:", err)
	}
	d.RequiresStages[0].Revision = first.Output
	_, err = s.Detail(f.planner, d)
	f.must(err)
}
