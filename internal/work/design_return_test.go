package work_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestDesignReturnKeepsOriginalAuthority(t *testing.T) {
	p, s, actor, designer, draft, first, d, original := offeredDesign(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manager := p.Manager
	// Another design is under way all the time.
	draft.Previous = first.Revision
	draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "editor input"})
	next, err := s.OfferDraft(actor, draft)
	must(err)
	r, err := s.ReviewComparison(manager, work.Comparison{Revision: next.Revision, Assignment: "editor", Decision: "release", Reason: "matches", Evidence: "checked editing"})
	must(err)
	_, launch, err := s.TakeDesign(next.Revision, "editor", r.Ref, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, project.Session{Home: manager.Home, ID: "editor"}))
	owedDesigner := func() []work.Owed {
		t.Helper()
		all, err := s.Owed()
		must(err)
		return slices.DeleteFunc(all, func(o work.Owed) bool { return *o.Session != designer })
	}
	cmp := work.Comparison{Revision: original.Output, Assignment: original.PlanningJob, Decision: "return", Reason: "clarify line endings", Evidence: "missing CRLF case"}
	returned, err := s.ReviewPlanning(manager, cmp)
	must(err)
	link := work.DesignReturn{Review: d.Review, Output: original.Output, Decision: returned.Ref}
	// What Assign gives back shows in the designer's assignments, never as a
	// first start of another designer.
	owes := func(want ...string) {
		t.Helper()
		_, err := s.Assign()
		must(err)
		var got []string
		for _, o := range owedDesigner() {
			got = append(got, o.Decision)
		}
		if due := starting(t, s, work.Design); !slices.Equal(got, want) || len(due) != 0 {
			t.Fatal("owed", got, "want", want, "due", due)
		}
	}
	withdraw := cmp
	withdraw.Previous, withdraw.Decision, withdraw.Reason = returned.Ref, "release", "original example covers this case"
	released, err := s.ReviewPlanning(manager, withdraw)
	must(err)
	owes()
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
	owes()
	must(s.Pause(manager, false))
	owes(returned.Ref)
	owes(returned.Ref)
	if err = s.ReturnDesign(returned.Ref); !errors.Is(err, work.ErrStale) {
		t.Fatal("gave the same return back twice", err)
	}
	retry, err := work.Open(p)
	must(err)
	defer retry.Close()
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.Architecture.Active) != 2 || inv.Architecture.Active[0].Review != d.Review || len(inv.DesignRevisions) != 1 || !reflect.DeepEqual(inv.DesignRevisions[0].Prior, original) {
		t.Fatal(inv)
	}
	owed := owedDesigner()
	if len(owed) != 1 || owed[0].Subject != original.Output || owed[0].Decision != returned.Ref || owed[0].Reason != cmp.Reason {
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
	if len(inv.Architecture.Active) != 1 || len(inv.HeldPlanning) != 1 || inv.HeldPlanning[0].Output != fixed.Output || inv.HeldPlanning[0].PlanningReview != nil || inv.DesignRevisions[0].Replacement != fixed.Output {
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
	if !reflect.DeepEqual(again, fixed) {
		t.Fatal(again)
	}
	inv, err = work.Inspect(p)
	must(err)
	if len(inv.ReleasedPlanning) != 1 || inv.ReleasedPlanning[0].Output != fixed.Output || len(inv.HeldPlanning) != 0 {
		t.Fatal(inv)
	}
}

// The manager judges the design that its designer stands by.
func TestDesignIsReplacedUntilItIsJudged(t *testing.T) {
	p, s, _, designer, _, _, d, first := offeredDesign(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	offer := func(trace string) work.DesignReceipt {
		t.Helper()
		d.Trace = trace
		r, err := s.OfferFunctional(designer, d)
		must(err)
		return r
	}
	judge := func(r work.DesignReceipt, decision string) error {
		_, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: r.Output, Assignment: r.PlanningJob, Decision: decision, Reason: decision, Evidence: "compared"})
		return err
	}
	// The manager is told of the last one only, and can judge no other.
	stands := func(replaced, last work.DesignReceipt) {
		t.Helper()
		if told := judged(t, s, work.Design); len(told) != 1 || told[0].Revision != last.Output {
			t.Fatal("told", told, "want", last.Output)
		}
		if err := judge(replaced, "release"); !errors.Is(err, work.ErrStale) {
			t.Fatal("judged a replaced design", err)
		}
	}
	decided := func() {
		t.Helper()
		d.Trace = "too late"
		if _, err := s.OfferFunctional(designer, d); err == nil || err.Error() != "The manager has decided about this design. A changed one can be handed in after a return." {
			t.Fatal(err)
		}
	}

	second := offer("second")
	stands(first, second)
	must(judge(second, "return"))
	decided() // The return has not reached the designer yet.
	_, err := s.Assign()
	must(err)

	third := offer("third")
	fourth := offer("fourth")
	stands(third, fourth)
	inv, err := work.Inspect(p)
	must(err)
	if r := inv.DesignRevisions; len(r) != 1 || r[0].Output != second.Output || r[0].Replacement != fourth.Output {
		t.Fatal(r)
	}
	must(judge(fourth, "release"))
	decided()
}
