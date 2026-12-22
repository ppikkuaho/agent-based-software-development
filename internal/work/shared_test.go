package work_test

import (
	"encoding/json"
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestDesignsShareOneImplementation(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	owner := work.ImplementationPlan{PlanningRequest: read, Sequence: "read and edit", Parallel: "none", Verification: "show and update text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Note", Description: "Read and edit text", Size: "small"}}}
	original, err := s.RecordPlan(planner, owner)
	must(err)
	target, err := s.PlannerTarget()
	must(err)
	second, err := s.TakeNextPlanning(target, edit, t.TempDir())
	must(err)
	must(s.AttachInitial(second, planner))
	other := work.ImplementationPlan{PlanningRequest: edit, Sequence: "same change", Parallel: "none", Verification: "preserve conflict", Alignment: "checked", Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: original.Revision}}}
	bad := other
	bad.Shared = []work.SharedCoverage{{Stage: "edit", Ticket: "no such ticket", Plan: original.Revision}}
	if _, err = s.RecordPlan(planner, bad); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	shared, err := s.RecordPlan(planner, other)
	must(err)
	check := func(impact bool) {
		t.Helper()
		inv, err := work.Inspect(p)
		must(err)
		if len(inv.PlannerAssignments) != 2 || len(inv.Attempts) != 0 {
			t.Fatal(inv)
		}
		for _, a := range inv.PlannerAssignments {
			if a.NeedsImpactReview != impact {
				t.Fatal(a)
			}
		}
	}
	check(false)
	owner.Previous = original.Revision
	owner.Tickets[0].Ticket = "new"
	if _, err = s.RecordPlan(planner, owner); err == nil {
		t.Fatal("removed shared implementation")
	}
	owner.Tickets[0].Ticket = "T"
	owner.Tickets[0].Description = "Read and edit multiline text"
	changed, err := s.RecordPlan(planner, owner)
	must(err)
	check(true)
	replay, err := s.RecordPlan(planner, other)
	must(err)
	if replay != shared {
		t.Fatal(replay)
	}
	other.Previous = shared.Revision
	if _, err = s.RecordPlan(planner, other); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	other.Shared[0].Plan = changed.Revision
	other.Tickets = []work.PlannedTicket{{Ticket: "E", Stage: "edit", Title: "Encoding", Description: "Round trip line endings", Size: "small"}}
	common, err := s.RecordPlan(planner, other)
	must(err)
	check(false)
	// Reciprocal coverage is not a dependency cycle. Adding a link to E
	// changes the reader plan, not T's content or its release.
	owner.Previous = changed.Revision
	owner.Shared = []work.SharedCoverage{{Stage: "read", Ticket: "E", Plan: common.Revision}}
	_, err = s.RecordPlan(planner, owner)
	must(err)
	check(false)
	other.Previous = common.Revision
	other.Verification = "additional conflict check"
	_, err = s.RecordPlan(planner, other)
	must(err)
	check(false)
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "hold", Reason: "clarify", Evidence: "missing conflict case"})
	must(err)
	check(true)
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
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	take := func(req work.PlanningRequest) {
		t.Helper()
		target, err := s.PlannerTarget()
		must(err)
		r, err := s.TakeNextPlanning(target, req, t.TempDir())
		must(err)
		must(s.AttachInitial(r, planner))
	}
	owner := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Note", Description: "Read and edit", Size: "small"}}}
	initial, err := s.RecordPlan(planner, owner)
	must(err)
	take(edit)
	old := work.ImplementationPlan{PlanningRequest: edit, Sequence: "after T", Parallel: "none", Verification: "edit", Alignment: "checked", Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: initial.Revision}}, Tickets: []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Save", Description: "Save edits", Size: "small", Requires: []string{"T"}}}}
	earlier, err := s.RecordPlan(planner, old)
	must(err)
	returned, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "return", Reason: "edit independently", Evidence: "new case"})
	must(err)
	raw, err := p.Revision(edit.Output)
	must(err)
	var design work.FunctionalDesign
	must(json.Unmarshal([]byte(raw), &design))
	design.Return = &work.DesignReturn{Review: design.Review, Output: edit.Output, Decision: returned.Ref}
	editor := project.Session{Home: p.Manager.Home, ID: "editor"}
	must(s.TakeDesignReturn(editor, *design.Return))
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
		t.Fatal("pending replacement dropped links")
	}
	next.Shared = nil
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
