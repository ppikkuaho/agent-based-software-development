package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/work"
)

func TestDesignReturnKeepsOriginalAuthority(t *testing.T) {
	p, s, actor, designer, _, _, d, original := offeredDesign(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manager := p.Manager
	cmp := work.Comparison{Revision: original.Output, Assignment: original.PlanningJob, Decision: "return", Reason: "clarify line endings", Evidence: "missing CRLF case"}
	returned, err := s.ReviewPlanning(manager, cmp)
	must(err)
	link := work.DesignReturn{Review: d.Review, Output: original.Output, Decision: returned.Ref}
	due := func(want ...work.DesignDue) {
		t.Helper()
		got, err := s.DesignsDue()
		must(err)
		if !slices.Equal(got, want) {
			t.Fatal("due", got, "want", want)
		}
	}
	due(work.DesignDue{Decision: returned.Ref, Returned: true})
	withdraw := cmp
	withdraw.Previous, withdraw.Decision, withdraw.Reason = returned.Ref, "release", "original example covers this case"
	released, err := s.ReviewPlanning(manager, withdraw)
	must(err)
	due()
	if err = s.ReturnDesign(returned.Ref); !errors.Is(err, work.ErrStale) {
		t.Fatal("gave back a withdrawn return", err)
	}
	cmp.Previous = released.Ref
	returned, err = s.ReviewPlanning(manager, cmp)
	must(err)
	link.Decision = returned.Ref
	must(s.Pause(manager, true))
	if err = s.ReturnDesign(returned.Ref); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(manager, false))
	must(s.ReturnDesign(returned.Ref))
	due()
	if err = s.ReturnDesign(returned.Ref); !errors.Is(err, work.ErrStale) {
		t.Fatal("gave the same return back twice", err)
	}
	retry, err := work.Open(p)
	must(err)
	defer retry.Close()
	inv, err := work.Inspect(p)
	must(err)
	if inv.Architecture.Active == nil || inv.Architecture.Active.Review != d.Review || len(inv.DesignRevisions) != 1 || inv.DesignRevisions[0].Prior != original {
		t.Fatal(inv)
	}
	owed, err := s.Owed()
	must(err)
	if len(owed) != 1 || *owed[0].Session != designer || owed[0].Subject != original.Output || owed[0].Decision != returned.Ref || owed[0].Reason != cmp.Reason {
		t.Fatal(owed)
	}
	if _, err = retry.OfferFunctional(actor, d); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("architect answered for the designer", err)
	}
	// An answer with no change in the text is still a new, held handoff, linked
	// to what was returned without the designer copying references.
	fixed, err := retry.OfferFunctional(designer, d)
	must(err)
	if fixed.Output == original.Output || fixed.PlanningJob == original.PlanningJob {
		t.Fatal(fixed)
	}
	inv, err = work.Inspect(p)
	must(err)
	if inv.Architecture.Active != nil || len(inv.HeldPlanning) != 1 || inv.HeldPlanning[0].Output != fixed.Output || inv.HeldPlanning[0].PlanningReview != nil || inv.DesignRevisions[0].Replacement != fixed.Output {
		t.Fatal(inv)
	}
	if inv.DesignRevisions[0].DesignReturn != link {
		t.Fatal(inv.DesignRevisions[0])
	}
	replay, err := retry.ReviewPlanning(manager, cmp)
	must(err)
	if replay != returned {
		t.Fatal(replay)
	}
	cmp.Decision = "release"
	cmp.Previous = returned.Ref
	if _, err = s.ReviewPlanning(manager, cmp); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	cmp.Revision, cmp.Assignment, cmp.Previous = fixed.Output, fixed.PlanningJob, ""
	cmp.Reason, cmp.Evidence = "corrected", "CRLF covered"
	_, err = s.ReviewPlanning(manager, cmp)
	must(err)
	again, err := s.OfferFunctional(designer, d)
	must(err)
	if again != fixed {
		t.Fatal(again)
	}
	inv, err = work.Inspect(p)
	must(err)
	if len(inv.ReleasedPlanning) != 1 || inv.ReleasedPlanning[0].Output != fixed.Output || len(inv.HeldPlanning) != 0 {
		t.Fatal(inv)
	}
}
