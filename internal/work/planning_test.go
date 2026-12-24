package work_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func offeredDesign(t *testing.T, requires ...string) (project.Project, *work.Store, project.Session, project.Session, work.ArchitectureDraft, work.ArchitectureOffer, work.FunctionalDesign, work.DesignReceipt) {
	t.Helper()
	return offeredStages(t, work.FunctionalStage{Stage: "read", Criteria: "preserve lines", Requires: requires})
}

func offeredStages(t *testing.T, stages ...work.FunctionalStage) (project.Project, *work.Store, project.Session, project.Session, work.ArchitectureDraft, work.ArchitectureOffer, work.FunctionalDesign, work.DesignReceipt) {
	t.Helper()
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
	o := worktest.Offer(t, p, s, stages...)
	return p, s, o.Architect, o.Designer, o.Draft, o.Architecture, o.Design, o.Output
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

// A design costs hours. A hold and a release of its assignment only stop and
// continue it, and only a release with another text needs another designer.
func TestOneDesignerForEachText(t *testing.T) {
	p, s, architect, reader, draft, offer, d, handed := offeredDesign(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	last := map[string]string{"reader": d.Review}
	decide := func(id, decision string) {
		t.Helper()
		r, err := s.ReviewComparison(p.Manager, work.Comparison{Revision: offer.Revision, Assignment: id, Previous: last[id], Decision: decision, Reason: decision, Evidence: "checked"})
		must(err)
		last[id] = r.Ref
	}
	due := func(want ...string) {
		t.Helper()
		_, err := s.Assign()
		must(err)
		var got []string
		for _, f := range starting(t, s, work.Design) {
			got = append(got, f.Release)
		}
		if !slices.Equal(got, want) {
			t.Fatal("due", got, "want", want)
		}
	}
	revise := func(change func()) {
		t.Helper()
		draft.Previous = offer.Revision
		change()
		var err error
		offer, err = s.OfferDraft(architect, draft)
		must(err)
	}

	// Handed in, and its assignment held.
	decide("reader", "hold")
	plan := work.Comparison{Revision: handed.Output, Assignment: handed.PlanningJob, Decision: "return", Reason: "clarify", Evidence: "compared"}
	if _, err := s.ReviewPlanning(p.Manager, plan); !errors.Is(err, work.ErrStale) {
		t.Fatal("judged under a hold", err)
	}
	due()
	decide("reader", "release")
	due()
	_, err := s.ReviewPlanning(p.Manager, plan)
	must(err)
	due() // It went back to its designer, who is at work again.
	decide("reader", "hold")

	// The release comes with the next architecture, which leaves the text alone.
	revise(func() {
		draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "editor input"})
	})
	decide("reader", "release")
	due()
	inv, err := work.Inspect(p)
	must(err)
	if a := inv.Architecture.Active; len(a) != 1 || a[0].Review != d.Review || a[0].NeedsImpactReview {
		t.Fatal("the designer at work", a)
	}
	d.Trace = "clarified"
	handed, err = s.OfferFunctional(reader, d)
	must(err)
	plan.Revision, plan.Assignment, plan.Decision = handed.Output, handed.PlanningJob, "release"
	released, err := s.ReviewPlanning(p.Manager, plan)
	must(err)
	if plans := starting(t, s, work.Planning); len(plans) != 1 || plans[0].Planning.Output != handed.Output {
		t.Fatal("not planned", plans)
	}
	_, err = s.PlannerInput(work.PlanningRequest{Job: handed.PlanningJob, Output: handed.Output, Release: released.Ref})
	must(err)

	// Nobody has begun the editor, so its latest release starts one, once.
	decide("editor", "release")
	decide("editor", "hold")
	decide("editor", "release")
	due(last["editor"])
	_, _, err = s.TakeDesign(offer.Revision, "editor", last["editor"], t.TempDir())
	must(err)
	due()

	// That start got no session, so a new release starts one, once.
	decide("editor", "hold")
	decide("editor", "release")
	due(last["editor"])
	_, launch, err := s.TakeDesign(offer.Revision, "editor", last["editor"], t.TempDir())
	must(err)
	must(s.AttachInitial(launch, project.Session{Home: p.Manager.Home, ID: "editor"}))
	decide("editor", "hold")
	decide("editor", "release")
	due()

	// Another text needs another designer, though the first is at work.
	revise(func() { draft.Assignments[1].Basis = "changed editor input" })
	last["editor"] = ""
	decide("editor", "release")
	due(last["editor"])
}
