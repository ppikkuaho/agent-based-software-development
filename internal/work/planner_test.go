package work_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func planningPair(t *testing.T, readerRequires ...string) (project.Project, *work.Store, work.PlanningRequest, work.PlanningRequest) {
	t.Helper()
	p, s, architect, _, draft, first, _, reader := offeredDesign(t, readerRequires...)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	release := func(o work.DesignReceipt) work.PlanningRequest {
		r, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: o.Output, Assignment: o.PlanningJob, Decision: "release", Reason: "matches", Evidence: "private comparison"})
		must(err)
		return work.PlanningRequest{Job: o.PlanningJob, Output: o.Output, Release: r.Ref}
	}
	read := release(reader)
	draft.Previous = first.Revision
	draft.Architecture = "second architecture"
	draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "editor input"})
	next, err := s.OfferDraft(architect, draft)
	must(err)
	r, err := s.ReviewComparison(p.Manager, work.Comparison{Revision: next.Revision, Assignment: "editor", Decision: "release", Reason: "matches", Evidence: "checked editing"})
	must(err)
	_, reservation, err := s.TakeDesign(next.Revision, "editor", r.Ref, t.TempDir())
	must(err)
	actor := project.Session{Home: p.Manager.Home, ID: "editor"}
	must(s.AttachInitial(reservation, actor))
	editor, err := s.OfferFunctional(actor, work.FunctionalDesign{Review: r.Ref, Design: "editor design", Trace: "map edit", Planning: "plan editing", Stages: []work.FunctionalStage{{Stage: "edit", Criteria: "retain conflict", Requires: []string{"read"}}}})
	must(err)
	return p, s, read, release(editor)
}

func TestFirstPlannerReservation(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	input, err := s.PlannerInput(read)
	must(err)
	if input.Source.Architecture != "read notes" || input.Source.Basis != "reader input" || input.Functional.Design != "reader design" || input.PlanningRequest != read {
		t.Fatal(input)
	}
	input, err = s.PlannerInput(edit)
	must(err)
	if input.Source.Architecture != "second architecture" || input.Functional.Stages[0].Requires[0] != "read" {
		t.Fatal(input)
	}
	hold := work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "hold", Reason: "clarification", Evidence: "new example"}
	decision, err := s.ReviewPlanning(p.Manager, hold)
	must(err)
	if _, err = s.TakeFirstPlanning(work.Planner, edit, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	hold.Previous, hold.Decision = decision.Ref, "release"
	now, err := s.ReviewPlanning(p.Manager, hold)
	must(err)
	edit.Release = now.Ref
	r, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.NotStarted(r, "exec failed"))
	must(s.Pause(p.Manager, true))
	if _, err = s.TakeFirstPlanning(work.Planner, edit, t.TempDir()); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	other, err := work.Open(p)
	must(err)
	defer other.Close()
	type result struct {
		work.PlanningRequest
		work.Reservation
		err error
	}
	ready := make(chan struct{})
	results := make(chan result, 2)
	for client, req := range map[*work.Store]work.PlanningRequest{s: read, other: edit} {
		evidence := t.TempDir()
		go func() {
			<-ready
			reservation, err := client.TakeFirstPlanning(work.Planner, req, evidence)
			results <- result{req, reservation, err}
		}()
	}
	close(ready)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	must(win.err)
	if !errors.Is(lose.err, work.ErrReserved) {
		t.Fatal(lose.err)
	}
	reopened, err := work.Open(p)
	must(err)
	defer reopened.Close()
	if _, err = reopened.TakeFirstPlanning(work.Planner, lose.PlanningRequest, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("unconfirmed first launch retried", err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 1 || inv.PlannerAssignments[0].PlanningRequest != win.PlanningRequest || inv.PlannerAssignments[0].NeedsImpactReview {
		t.Fatal(inv)
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	must(s.AttachInitial(win.Reservation, planner))
	if err = s.NotStarted(win.Reservation, "late callback"); err == nil {
		t.Fatal("confirmed planner lost")
	}
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: win.Output, Assignment: win.PlanningRequest.Job, Previous: win.Release, Decision: "return", Reason: "drift", Evidence: "finding"})
	must(err)
	inv, err = work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 1 || !inv.PlannerAssignments[0].NeedsImpactReview || len(inv.ReleasedPlanning) != 1 || inv.ReleasedPlanning[0].PlanningJob != lose.PlanningRequest.Job {
		t.Fatal(inv)
	}
}

// Protects: a planner that rightly waits for a better design gets it, and is not
// held to a plan for a version that no longer counts. The other tests return a
// design only after its plan, where nothing stands in the way of the next one.
func TestReturnedDesignIsNotOwedAPlan(t *testing.T) {
	f := producing(t)
	owes := func(when string, want ...string) {
		t.Helper()
		starts, err := f.s.Assign()
		f.must(err)
		for _, start := range starts {
			if start.Kind == work.Planning && start.Planning != f.edit {
				t.Fatal(when, "another planner starts", start)
			}
		}
		duties, err := f.s.Duties() // Owed, as the page has it
		f.must(err)
		var got []string
		for _, d := range duties {
			if d.Kind == work.Planning {
				if d.Job != work.Planner || *d.Session != f.planner {
					t.Fatal(when, "owed by", d)
				}
				got = append(got, d.Subject+" "+d.Decision)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatal(when, "owed", got, "want", want)
		}
	}
	first := f.read.Output + " " // Its first prompt had this one.
	owes("at first", first)
	held := f.review(f.read, f.read.Release, "hold")
	owes("on hold", first)
	again := f.review(f.read, held, "release")
	owes("released again", first)
	returned := f.review(f.read, again, "return")
	owes("returned")

	raw, err := f.p.Revision(f.read.Output)
	f.must(err)
	var design work.FunctionalDesign
	f.must(json.Unmarshal([]byte(raw), &design))
	design.Design, design.Return = "corrected", &work.DesignReturn{Review: design.Review, Output: f.read.Output, Decision: returned}
	fixed, err := f.s.OfferFunctional(project.Session{Home: f.p.Manager.Home, ID: "designer"}, design)
	f.must(err)
	owes("handed in again")
	next := work.PlanningRequest{Job: fixed.PlanningJob, Output: fixed.Output}
	next.Release = f.review(next, "", "release")
	owes("the new version", next.Output+" "+next.Release) // With its release it is sent as a message.

	// The architecture replaces the assignment by one with another text.
	inv, err := work.Inspect(f.p)
	f.must(err)
	raw, err = f.p.Revision(inv.Architecture.Offer.Revision)
	f.must(err)
	var draft work.ArchitectureDraft
	f.must(json.Unmarshal([]byte(raw), &draft))
	draft.Previous = inv.Architecture.Offer.Revision
	draft.Assignments[0].Basis = "another reader"
	_, err = f.s.OfferDraft(project.Session{Home: f.p.Manager.Home, ID: "architect"}, draft)
	f.must(err)
	owes("replaced")
}
