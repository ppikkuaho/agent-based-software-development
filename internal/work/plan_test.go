package work_test

import (
	"encoding/json"
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestRecordedPlanIsNotAnOrder(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.TakeFirstPlanning(read, t.TempDir())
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
	must(s.AuthorizePrepared(p.Manager, "different grant", 1))
	must(s.Release(p.Manager, work.Release{Stage: "different", Revision: "v1", Review: "check"}))
	order := work.Order{Ticket: "load", Stage: "different", Revision: "v1", Title: "override", Goal: "different work", Size: "small", Boundaries: "one file", Sources: "brief", Acceptance: "read", Verification: "check"}
	if err = s.Prepare(p.Manager, order); !errors.Is(err, work.ErrChanged) {
		t.Fatal(err)
	}
	// Prepared and planned dependencies share identities. Neither writer
	// may introduce a cycle through the other writer's existing edges.
	order.Ticket = "existing"
	must(s.Prepare(p.Manager, order))
	next.Previous = revised.Revision
	next.Tickets = []work.PlannedTicket{first, second}
	next.Tickets[0].Requires = []string{"existing"}
	_, err = s.RecordPlan(planner, next)
	must(err)
	must(s.Release(p.Manager, work.Release{Stage: "different", Revision: "v2", Review: "check", Previous: "v1"}))
	order.Revision = "v2"
	order.Requires = []string{"view"}
	if err = s.Prepare(p.Manager, order); err == nil {
		t.Fatal("cycle added by prepared order")
	}
	order.Ticket = "other"
	must(s.Prepare(p.Manager, order))
	order.Ticket = "existing"
	order.Requires = nil
	must(s.Prepare(p.Manager, order))

	// Only the prepared order still points at view. The reverse edge has
	// to survive plan revision, but an independent forward reference is fine.
	isolated := order
	isolated.Ticket = "future-client"
	isolated.Requires = []string{"not-yet-prepared"}
	must(s.Prepare(p.Manager, isolated))
	inv, err = work.Inspect(p)
	must(err)
	next.Previous = inv.PlannerAssignments[0].Plan.Revision
	next.Tickets = next.Tickets[:1]
	if _, err = s.RecordPlan(planner, next); err == nil {
		t.Fatal("orphaned prepared dependency")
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
		f.land(f.start(ticket, f.order(old, ticket)).Attempt, "")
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
	f.must(f.s.AssignPlanning(next))
	for _, id := range []string{"done", "kept"} {
		reused := work.ImplementationPlan{PlanningRequest: next, Sequence: "again", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: id, Stage: "read", Title: id, Description: id, Size: "small"}}}
		if _, err = f.s.RecordPlan(f.planner, reused); err == nil {
			t.Fatal("reused", id)
		}
	}
	f.plan(next, "read", "", "rest")
}
