package work_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A release can survive loss of a retained file. Simulate that on a separate
// registry copy, never by dropping material from the original project.
func TestDesignRequiresAvailableMaterial(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	actor := project.Session{Home: home, ID: "architect"}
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
	brief, err := p.Retain("project assignment")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	r, err := s.ReserveInitial(entry, entry.ArchitectureJob, t.TempDir())
	must(err)
	must(s.AttachInitial(r, actor))
	draft := work.ArchitectureDraft{Job: entry.ArchitectureJob, Architecture: "separate reader and editor", Trace: "map", Rationale: "independent", Assignments: []work.DesignAssignment{{ID: "reader", Basis: "reader input"}, {ID: "editor", Basis: "editor input"}}}
	o, err := s.OfferDraft(actor, draft)
	must(err)
	refs := map[string]string{"manifest": o.Revision, "trace": o.Trace, "rationale": o.Rationale}
	for _, a := range o.Assignments {
		refs[a.ID] = a.Basis
		review, err := s.ReviewComparison(manager, work.Comparison{Revision: o.Revision, Assignment: a.ID, Decision: "release", Reason: "matches", Evidence: "checked " + a.ID})
		must(err)
		refs[a.ID+" review"] = review.Ref
	}
	must(s.Close())
	for name, ref := range refs {
		t.Run(name, func(t *testing.T) {
			copyHome := t.TempDir()
			if err := os.CopyFS(copyHome, os.DirFS(home)); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", copyHome)
			dir, err := p.ExistingOperations()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = p.Revision(ref); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(filepath.Join(dir, "revisions", ref)); err != nil {
				t.Fatal(err)
			}
			client, err := work.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, _, err = client.TakeDesign(o.Revision, "editor", refs["editor review"], t.TempDir())
			if name == "reader" || name == "reader review" {
				if err != nil {
					t.Fatal("unrelated loss blocked editor", err)
				}
				return
			}
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("missing material did not block editor", err)
			}
			_, _, err = client.TakeDesign(o.Revision, "reader", refs["reader review"], t.TempDir())
			if name == "editor" || name == "editor review" {
				if err != nil {
					t.Fatal("failed editor start blocked reader", err)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("missing common material did not block reader", err)
			}
		})
	}

	client, err := work.Open(p)
	must(err)
	defer client.Close()
	input, err := client.DesignInput(o.Revision, "reader", refs["reader review"])
	must(err)
	if input.Basis != "reader input" || input.Architecture != draft.Architecture {
		t.Fatal(input)
	}
	// The architecture changes after preparation but before the final start.
	draft.Previous = o.Revision
	draft.Architecture = "revised architecture"
	current, err := client.OfferDraft(actor, draft)
	must(err)
	inherited, err := client.DesignInput(current.Revision, "reader", input.Review)
	must(err)
	if inherited.Architecture != input.Architecture || inherited.Basis != input.Basis {
		t.Fatal("inherited release substituted unreviewed material", inherited)
	}
	approved, err := client.ReviewComparison(manager, work.Comparison{Revision: current.Revision, Assignment: "editor", Previous: refs["editor review"], Decision: "release", Reason: "checked change", Evidence: "compared revised editor"})
	must(err)
	refs["editor review"] = approved.Ref
	updated, err := client.DesignInput(current.Revision, "editor", approved.Ref)
	must(err)
	if updated.Architecture != draft.Architecture {
		t.Fatal("ignored explicit re-review", updated)
	}
	if _, _, err = client.TakeDesign(input.Revision, input.Assignment, input.Review, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	_, failed, err := client.TakeDesign(current.Revision, "reader", input.Review, t.TempDir())
	must(err)
	must(client.NotStarted(failed, "exec failed"))
	start, live, err := client.TakeDesign(current.Revision, "reader", input.Review, t.TempDir())
	must(err)
	if client.NotStarted(failed, "late failure") == nil {
		t.Fatal("stale failure cleared the new reservation")
	}
	if _, _, err = client.TakeDesign(current.Revision, "editor", refs["editor review"], t.TempDir()); !errors.Is(err, work.ErrDesignerBusy) {
		t.Fatal(err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.Launches) != 3 || inv.Launches[1].NotStarted != "exec failed" || inv.Launches[2].Session != nil || inv.Architecture.Active == nil || *inv.Architecture.Active != start {
		t.Fatal(inv)
	}
	must(client.AttachInitial(live, project.Session{Home: home, ID: "designer"}))
	if client.NotStarted(live, "late") == nil {
		t.Fatal("a confirmed start was cleared")
	}

	// Supersede only the active reader while its result is in flight.
	designer := project.Session{Home: home, ID: "designer"}
	draft.Previous = current.Revision
	draft.Assignments[0].Basis = "changed reader requirements"
	next, err := client.OfferDraft(actor, draft)
	must(err)
	must(client.Pause(manager, true))
	d := work.FunctionalDesign{Review: input.Review, Design: "reader design", Trace: "read mapping", Planning: "plan reading", Stages: []work.FunctionalStage{{Stage: "read", Criteria: "preserve line breaks", Requires: []string{"open"}}}}
	if _, err = client.OfferFunctional(actor, d); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("wrong designer", err)
	}
	bad := d
	bad.Stages = []work.FunctionalStage{{Stage: "read"}}
	if _, err = client.OfferFunctional(designer, bad); err == nil {
		t.Fatal("missing acceptance criteria")
	}
	inv, err = work.Inspect(p)
	must(err)
	if inv.Architecture.Active == nil || len(inv.HeldPlanning) != 0 {
		t.Fatal(inv)
	}
	receipt, err := client.OfferFunctional(designer, d)
	must(err)
	inv, err = work.Inspect(p)
	must(err)
	if !inv.Paused || inv.Architecture.Active != nil || len(inv.HeldPlanning) != 1 {
		t.Fatal(inv)
	}
	held := inv.HeldPlanning[0]
	if held.DesignReceipt != receipt || held.DesignStart != start || !held.NeedsImpactReview || held.ReviewedRevision != input.Revision || held.PlanningJob == "" {
		t.Fatal(held)
	}
	must(client.Pause(manager, false))
	other, editorLaunch, err := client.TakeDesign(next.Revision, "editor", approved.Ref, t.TempDir())
	must(err)
	restarted, err := work.Open(p)
	must(err)
	defer restarted.Close()
	old, err := restarted.OfferFunctional(designer, d)
	must(err)
	if old != receipt {
		t.Fatal("replay changed receipt")
	}
	d.Trace = "changed trace"
	if _, err = restarted.OfferFunctional(designer, d); !errors.Is(err, work.ErrChanged) {
		t.Fatal(err)
	}
	inv, err = work.Inspect(p)
	must(err)
	if inv.Architecture.Active == nil || *inv.Architecture.Active != other || len(inv.HeldPlanning) != 1 || inv.HeldPlanning[0] != held {
		t.Fatal("late offer disturbed the new designer", inv)
	}

	// A new release after a hold is not a replay, even on the same offer.
	editor := project.Session{Home: home, ID: "editor"}
	must(client.AttachInitial(editorLaunch, editor))
	output := work.FunctionalDesign{Review: approved.Ref, Design: "edit", Trace: "map", Planning: "plan edit", Stages: []work.FunctionalStage{{Stage: "edit", Criteria: "retain conflict"}}}
	prior, err := client.OfferFunctional(editor, output)
	must(err)
	if _, _, err = client.TakeDesign(next.Revision, "editor", approved.Ref, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("finished release started twice", err)
	}
	c := work.Comparison{Revision: next.Revision, Assignment: "editor", Previous: approved.Ref, Decision: "hold", Reason: "clarify", Evidence: "missing example"}
	hold, err := client.ReviewComparison(manager, c)
	must(err)
	c.Previous, c.Decision, c.Reason, c.Evidence = hold.Ref, "release", "resolved", "reviewed example"
	released, err := client.ReviewComparison(manager, c)
	must(err)
	_, _, err = client.TakeDesign(next.Revision, "editor", released.Ref, t.TempDir())
	must(err)
	replay, err := client.OfferFunctional(editor, output)
	must(err)
	inv, err = work.Inspect(p)
	must(err)
	if replay != prior || inv.Architecture.Active == nil || inv.Architecture.Active.Review != released.Ref || len(inv.HeldPlanning) != 2 || !inv.HeldPlanning[1].NeedsImpactReview {
		t.Fatal(inv)
	}

}
