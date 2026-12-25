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

func TestCorrectedDesignRetiresOnlySupersededPlanEdges(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	take := func(req work.PlanningRequest) {
		t.Helper()
		must(s.AssignPlanning(work.Planner, req))
	}
	owner := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Note", Description: "Read and edit", Size: "small"}}}
	initial, err := s.RecordPlan(planner, owner)
	must(err)
	take(edit)
	old := work.ImplementationPlan{PlanningRequest: edit, Sequence: "after T", Parallel: "none", Verification: "edit", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Save", Description: "Save edits", Size: "small", Requires: []string{"T"}}}}
	earlier, err := s.RecordPlan(planner, old)
	must(err)
	returned, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "return", Reason: "edit independently", Evidence: "new case"})
	must(err)
	raw, err := p.Revision(edit.Output)
	must(err)
	var design work.FunctionalDesign
	must(json.Unmarshal([]byte(raw), &design))
	editor := project.Session{Home: p.Manager.Home, ID: "editor"}
	must(s.ReturnDesign(returned.Ref))
	design.Design = "independent edit"
	fixed, err := s.OfferFunctional(editor, design)
	must(err)
	released, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Decision: "release", Reason: "corrected", Evidence: "checked"})
	must(err)
	next := old
	next.PlanningRequest = work.PlanningRequest{Job: fixed.PlanningJob, Output: fixed.Output, Release: released.Ref}
	take(next.PlanningRequest)
	owner.Previous = initial.Revision
	owner.Tickets[0].Ticket = "new"
	if _, err = s.RecordPlan(planner, owner); err == nil {
		t.Fatal("left out what another plan needs, before that is replaced")
	}
	next.Tickets = append([]work.PlannedTicket(nil), old.Tickets...)
	next.Tickets[0].Requires = nil
	_, err = s.RecordPlan(planner, next)
	must(err)
	replay, err := s.RecordPlan(planner, old)
	must(err)
	if replay != earlier {
		t.Fatal(replay)
	}
	old.Previous = earlier.Revision
	if _, err = s.RecordPlan(planner, old); !errors.Is(err, work.ErrStale) {
		t.Fatal("historical job revised", err)
	}
	_, err = s.RecordPlan(planner, owner)
	must(err)
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 3 || !inv.PlannerAssignments[1].Superseded || inv.PlannerAssignments[0].NeedsImpactReview || inv.PlannerAssignments[2].NeedsImpactReview {
		t.Fatal(inv)
	}
}
