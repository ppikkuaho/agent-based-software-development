package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func offeredDesign(t *testing.T, requires ...string) (project.Project, *work.Store, project.Session, project.Session, work.ArchitectureDraft, work.ArchitectureOffer, work.FunctionalDesign, work.DesignReceipt) {
	t.Helper()
	return offeredStages(t, work.FunctionalStage{Stage: "read", Criteria: "preserve lines", Requires: requires})
}

func offeredStages(t *testing.T, stages ...work.FunctionalStage) (project.Project, *work.Store, project.Session, project.Session, work.ArchitectureDraft, work.ArchitectureOffer, work.FunctionalDesign, work.DesignReceipt) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	actor := project.Session{Home: home, ID: "architect"}
	designer := project.Session{Home: home, ID: "designer"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "workspace"))
	must(err)
	s, err := work.Open(p)
	must(err)
	t.Cleanup(func() { s.Close() })
	brief, err := p.Retain("Preserve every line, including a final line without a newline. Example: a\nb")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	r, err := s.ReserveInitial(entry, entry.ArchitectureJob, t.TempDir())
	must(err)
	must(s.AttachInitial(r, actor))
	draft := work.ArchitectureDraft{Job: entry.ArchitectureJob, Architecture: "read notes", Trace: "map", Rationale: "why", Assignments: []work.DesignAssignment{{ID: "reader", Basis: "reader input"}}}
	o, err := s.OfferDraft(actor, draft)
	must(err)
	review, err := s.ReviewComparison(manager, work.Comparison{Revision: o.Revision, Assignment: "reader", Decision: "release", Reason: "matches", Evidence: "checked reader"})
	must(err)
	_, reservation, err := s.TakeDesign(o.Revision, "reader", review.Ref, t.TempDir())
	must(err)
	must(s.AttachInitial(reservation, designer))
	design := work.FunctionalDesign{Review: review.Ref, Design: "reader design", Trace: "map", Planning: "plan reading", Stages: stages}
	output, err := s.OfferFunctional(designer, design)
	must(err)
	return p, s, actor, designer, draft, o, design, output
}

func TestPlanningReviewFollowsDesignRelease(t *testing.T) {
	p, s, actor, designer, draft, o, _, output := offeredDesign(t)
	manager := p.Manager
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cmp := work.Comparison{Revision: output.Output, Assignment: output.PlanningJob, Decision: "release", Reason: "matches", Evidence: "preserves lines"}
	if _, err := s.ReviewPlanning(designer, cmp); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	bad := cmp
	bad.Assignment = "different"
	if _, err := s.ReviewPlanning(manager, bad); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	hold := cmp
	hold.Decision = "hold"
	hold.Reason = "need example"
	hold.Evidence = "line break example missing"
	other, err := work.Open(p)
	must(err)
	defer other.Close()
	type result struct {
		review work.DesignReview
		err    error
	}
	ch := make(chan result, 2)
	ready := make(chan struct{})
	for client, c := range map[*work.Store]work.Comparison{s: cmp, other: hold} {
		go func() { <-ready; decision, err := client.ReviewPlanning(manager, c); ch <- result{decision, err} }()
	}
	close(ready)
	win, lose := <-ch, <-ch
	if win.err != nil {
		win, lose = lose, win
	}
	must(win.err)
	if !errors.Is(lose.err, work.ErrStale) {
		t.Fatal("competing decision applied", lose.err)
	}
	if win.review.Decision == "hold" {
		cmp.Previous = win.review.Ref
	}
	release, err := s.ReviewPlanning(manager, cmp)
	must(err)
	view, err := work.Inspect(p)
	must(err)
	if len(view.HeldPlanning) != 0 || len(view.ReleasedPlanning) != 1 || *view.ReleasedPlanning[0].PlanningReview != release || len(view.Attempts) != 0 || view.Slots != nil {
		t.Fatal(view)
	}
	// The manager changes the architectural basis after planning was released.
	draft.Previous = o.Revision
	draft.Assignments[0].Basis = "new reader behavior"
	_, err = s.OfferDraft(actor, draft)
	must(err)
	replay, err := other.ReviewPlanning(manager, cmp)
	must(err)
	if replay != release {
		t.Fatal(replay)
	}
	hold.Previous = release.Ref
	if _, err := s.ReviewPlanning(manager, hold); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	view, err = work.Inspect(p)
	must(err)
	if len(view.ReleasedPlanning) != 0 || len(view.HeldPlanning) != 1 || !view.HeldPlanning[0].NeedsImpactReview || *view.HeldPlanning[0].PlanningReview != release {
		t.Fatal(view)
	}
}
