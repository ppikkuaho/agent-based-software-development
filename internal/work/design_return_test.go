package work_test

import (
	"errors"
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
	prior, err := s.DesignReturnTarget(returned.Ref)
	must(err)
	withdraw := cmp
	withdraw.Previous, withdraw.Decision, withdraw.Reason = returned.Ref, "release", "original example covers this case"
	released, err := s.ReviewPlanning(manager, withdraw)
	must(err)
	if err = s.TakeDesignReturn(designer, link); !errors.Is(err, work.ErrStale) {
		t.Fatal("claimed withdrawn return", err)
	}
	if _, err = s.StartDesignReturn(prior, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal("started withdrawn return", err)
	}
	cmp.Previous = released.Ref
	returned, err = s.ReviewPlanning(manager, cmp)
	must(err)
	link.Decision = returned.Ref
	if s.TakeDesignReturn(actor, link) == nil {
		t.Fatal("architect took the designer's correction")
	}
	wrong := link
	wrong.Decision = "other"
	if s.TakeDesignReturn(designer, wrong) == nil {
		t.Fatal("wrong return")
	}
	must(s.Pause(manager, true))
	if err = s.TakeDesignReturn(designer, link); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(manager, false))
	turn, err := s.DesignReturnTarget(returned.Ref)
	must(err)
	if turn.Session != designer || turn.Request != link.Decision {
		t.Fatal(turn)
	}
	start, err := s.StartDesignReturn(turn, t.TempDir())
	must(err)
	must(s.NotStarted(start, "exec failed"))
	cleared, err := work.Inspect(p)
	must(err)
	if cleared.Architecture.Active != nil || len(cleared.DesignRevisions) != 0 || len(cleared.HeldPlanning) != 1 || cleared.HeldPlanning[0].Output != original.Output {
		t.Fatal(cleared)
	}
	start, err = s.StartDesignReturn(turn, t.TempDir())
	must(err)
	must(s.AttachInitial(start, designer))
	retry, err := work.Open(p)
	must(err)
	defer retry.Close()
	inv, err := work.Inspect(p)
	must(err)
	if inv.Architecture.Active == nil || inv.Architecture.Active.Review != d.Review || len(inv.DesignRevisions) != 1 || inv.DesignRevisions[0].Prior != original {
		t.Fatal(inv)
	}
	// The original claim succeeded, but the client never received its reply.
	must(retry.TakeDesignReturn(designer, link))
	if err = retry.TakeDesignReturn(designer, wrong); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	if err = retry.TakeDesignReturn(actor, link); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	after, err := work.Inspect(p)
	must(err)
	if len(after.DesignRevisions) != 1 || after.DesignRevisions[0] != inv.DesignRevisions[0] || after.Architecture.Active == nil || *after.Architecture.Active != *inv.Architecture.Active {
		t.Fatal(after)
	}
	old, err := retry.OfferFunctional(designer, d)
	must(err)
	if old != original {
		t.Fatal("lost prior receipt")
	}
	changed := d
	changed.Design += " including CRLF"
	if _, err = retry.OfferFunctional(designer, changed); err == nil {
		t.Fatal("unlinked correction")
	}
	// A response with no prose change is still a new, held handoff.
	response := d
	response.Return = &link
	fixed, err := retry.OfferFunctional(designer, response)
	must(err)
	if fixed.Output == original.Output || fixed.PlanningJob == original.PlanningJob {
		t.Fatal(fixed)
	}
	inv, err = work.Inspect(p)
	must(err)
	if inv.Architecture.Active != nil || len(inv.HeldPlanning) != 1 || inv.HeldPlanning[0].Output != fixed.Output || inv.HeldPlanning[0].PlanningReview != nil || inv.DesignRevisions[0].Replacement != fixed.Output {
		t.Fatal(inv)
	}
	if err = retry.TakeDesignReturn(designer, link); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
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
	old, err = s.OfferFunctional(designer, d)
	must(err)
	if old != original {
		t.Fatal(old)
	}
	again, err := s.OfferFunctional(designer, response)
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
