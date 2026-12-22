package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestArchitectureReview(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	architect := project.Session{Home: home, ID: "architect"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("want %v; got %v", expected, err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "workspace"))
	must(err)
	open := func() *work.Store { s, err := work.Open(p); must(err); t.Cleanup(func() { s.Close() }); return s }
	s := open()
	e, err := s.Begin(manager, work.Production{AssignmentRevision: "brief", VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	o := work.ArchitectureOffer{Job: e.ArchitectureJob, Revision: "v1", Trace: "trace1", Rationale: "why1", Assignments: []work.DesignAssignment{{ID: "edit", Basis: "edit-1"}, {ID: "read", Basis: "read-1"}}}
	want(s.OfferArchitecture(architect, o), work.ErrAuthority)
	r, err := s.ReserveInitial(e, o.Job, t.TempDir())
	must(err)
	must(s.AttachInitial(r, architect))
	want(s.OfferArchitecture(manager, o), work.ErrAuthority)
	must(s.OfferArchitecture(architect, o))
	must(open().OfferArchitecture(architect, o))
	bad := o
	bad.Trace = "different"
	want(s.OfferArchitecture(architect, bad), work.ErrChanged)
	if _, err = s.TakeDesign("v1", "read", ""); err == nil {
		t.Fatal("started before review")
	}
	read := work.DesignReview{Revision: "v1", Assignment: "read", Ref: "checked", Decision: "release", Reason: "matches original reading requirement"}
	want(s.ReviewDesign(architect, read), work.ErrAuthority)
	must(s.ReviewDesign(manager, read))
	edit := work.DesignReview{Revision: "v1", Assignment: "edit", Ref: "question", Decision: "hold", Reason: "missing conflict example"}
	must(s.ReviewDesign(manager, edit))
	if _, err = s.TakeDesign("v1", "edit", edit.Ref); err == nil {
		t.Fatal("started held assignment")
	}
	returned := edit
	returned.Ref = "drift"
	returned.Decision = "return"
	returned.Reason = "overwrites a concurrent edit"
	want(s.ReviewDesign(manager, returned), work.ErrStale)
	returned.Previous = edit.Ref
	must(s.ReviewDesign(manager, returned))
	must(s.ReviewDesign(manager, edit)) // lost reply cannot undo the return
	// Dropping the original assignment or changing it temporarily must not
	// hide the unresolved return when the very same basis resurfaces.
	previous := "v1"
	for _, rev := range []string{"modified", "reverted", "removed", "restored"} {
		next := work.ArchitectureOffer{Job: o.Job, Revision: rev, Previous: previous, Trace: "trace-" + rev, Rationale: "why-" + rev, Assignments: o.Assignments}
		if rev == "modified" {
			next.Assignments = []work.DesignAssignment{{ID: "edit", Basis: "different"}, o.Assignments[1]}
		}
		if rev == "removed" {
			next.Assignments = o.Assignments[1:]
		}
		must(s.OfferArchitecture(architect, next))
		previous = rev
		if rev == "removed" || rev == "modified" {
			continue
		}
		state, err := s.Architecture(rev)
		must(err)
		if state.Reviews["edit"] != returned || state.Reviews["read"] != read {
			t.Fatal("lost prior finding or unrelated release", state)
		}
		retry := work.DesignReview{Assignment: "edit", Decision: "release", Reason: "reread"}
		retry.Revision, retry.Previous, retry.Ref = rev, returned.Ref, "retry-"+rev
		if err = s.ReviewDesign(manager, retry); err == nil {
			t.Fatal("unchanged returned assignment released")
		}
	}
	v2 := work.ArchitectureOffer{Job: o.Job, Revision: "v2", Trace: "trace2", Rationale: "why2", Previous: previous, Assignments: []work.DesignAssignment{{ID: "edit", Basis: "edit-2"}, o.Assignments[1]}}
	must(s.OfferArchitecture(architect, v2))
	must(s.OfferArchitecture(architect, o))
	view, err := open().Architecture("v2")
	must(err)
	if !view.Current || len(view.Reviews) != 1 || view.Reviews["read"] != read {
		t.Fatal(view)
	}
	old, err := s.Architecture("v1")
	must(err)
	if old.Current || old.Reviews["edit"] != returned {
		t.Fatal(old)
	}
	fixed := work.DesignReview{Revision: "v1", Assignment: "edit", Ref: "resolved", Decision: "release", Reason: "retains proposal separately"}
	want(s.ReviewDesign(manager, fixed), work.ErrStale)
	fixed.Revision = "v2"
	must(s.ReviewDesign(manager, fixed))
	if _, err = s.TakeDesign("v1", "read", read.Ref); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	must(s.Pause(manager, true))
	_, err = s.TakeDesign("v2", "edit", fixed.Ref)
	want(err, work.ErrPaused)
	must(s.Pause(manager, false))
	type result struct {
		start work.DesignStart
		err   error
	}
	results := make(chan result, 2)
	other := open()
	for _, review := range []work.DesignReview{read, fixed} {
		go func() {
			start, err := other.TakeDesign("v2", review.Assignment, review.Ref)
			results <- result{start, err}
		}()
	}
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	must(win.err)
	want(lose.err, work.ErrDesignerBusy)
	v3 := work.ArchitectureOffer{Job: o.Job, Revision: "v3", Trace: "trace3", Rationale: "why3", Previous: "v2", Assignments: []work.DesignAssignment{win.start.DesignAssignment}}
	must(s.OfferArchitecture(architect, v3))
	view, err = s.Architecture("v3")
	must(err)
	if view.NeedsImpactReview || view.Active == nil || *view.Active != win.start {
		t.Fatal("unaffected assignment flagged", view)
	}
	v4 := work.ArchitectureOffer{Job: o.Job, Revision: "v4", Trace: "trace4", Rationale: "why4", Previous: "v3", Assignments: v2.Assignments}
	v4.Assignments = append([]work.DesignAssignment(nil), v4.Assignments...)
	for i, a := range v4.Assignments {
		if a.ID == win.start.ID {
			v4.Assignments[i].Basis = "changed"
		}
	}
	must(s.OfferArchitecture(architect, v4))
	view, err = other.Architecture("v4")
	must(err)
	if len(view.Reviews) != 0 || !view.NeedsImpactReview || view.Active == nil || *view.Active != win.start {
		t.Fatal("changed or reintroduced assignment inherited a release, or missing impact", view)
	}
	inv, err := work.Inspect(p)
	must(err)
	if inv.Architecture == nil || !inv.Architecture.NeedsImpactReview || inv.Architecture.Offer.Revision != "v4" {
		t.Fatal(inv)
	}
}
