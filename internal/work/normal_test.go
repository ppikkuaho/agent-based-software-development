package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestPlannedOrderAdmission(t *testing.T) {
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
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}, {Ticket: "I", Stage: "read", Title: "Index", Description: "Index text", Size: "small"}}}
	owner, err := s.RecordPlan(planner, reader)
	must(err)
	must(s.AssignPlanning(edit))
	editor := work.ImplementationPlan{PlanningRequest: edit, Sequence: "same delivery", Parallel: "none", Verification: "verify edit", Alignment: "checked editor", Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: owner.Revision}}}
	shared, err := s.RecordPlan(planner, editor)
	must(err)
	d := work.TicketDetail{Ticket: "T", Plans: []string{owner.Revision, shared.Revision}, Goal: "preserve user edits", Boundaries: "notes only", Sources: "current reader interface", Verification: "simulate conflict"}
	previous, err := s.Detail(planner, d)
	must(err)
	d.Previous = previous.Revision
	d.Goal = "preserve line breaks and edits"
	r, err := s.Detail(planner, d)
	must(err)
	independent := work.TicketDetail{Ticket: "I", Plans: []string{owner.Revision}, Goal: "index", Boundaries: "index only", Sources: "reader", Verification: "check index"}
	i, err := s.Detail(planner, independent)
	must(err)
	// Prose-only amendments to either plan don't require another order.
	reader.Previous, reader.Parallel = owner.Revision, "None."
	owner, err = s.RecordPlan(planner, reader)
	must(err)
	editor.Previous, editor.Alignment = shared.Revision, "Checked editor."
	shared, err = s.RecordPlan(planner, editor)
	must(err)
	inspect := func() work.Inventory { v, err := work.Inspect(p); must(err); return v }
	must(s.AuthorizePrepared(p.Manager, "trial only", 1))
	if _, err = s.Take("T", r.Revision); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("borrowed trial allowance", err)
	}
	// Without a number of implementers nothing can start, and only the manager
	// can set one. In a real run it believed that it had, and nobody was told.
	unstaffed := func() bool {
		all, err := s.Judgments()
		must(err)
		return slices.ContainsFunc(all, func(j work.Judgment) bool { return j.Kind == work.Unstaffed && j.To == "manager" })
	}
	if !unstaffed() {
		t.Fatal("the manager is not told that nobody may start")
	}
	if err = s.SetAllowance(planner, "normal allowance", 1); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	// A manager reads here whether production has its implementers. The trial's
	// grant of one said "not authorized" beside a number that was right.
	if v := inspect(); v.Slots != nil {
		t.Fatal("the trial's number shown as production's", *v.Slots)
	}
	must(s.SetAllowance(p.Manager, "try two", 2)) // The later number counts.
	if v := inspect(); v.Slots == nil || *v.Slots != 2 {
		t.Fatal("production's number not shown", v.Slots)
	}
	must(s.SetAllowance(p.Manager, "normal allowance", 1))
	if unstaffed() {
		t.Fatal("told although one may start")
	}
	if d, err := s.Demand(work.Supply{}, 4); err != nil || d != nil {
		t.Fatal("asked for orders again after an edit of the prose", d, err)
	}
	if err = s.SetAllowance(p.Manager, "", 2); err == nil {
		t.Fatal(err)
	}
	if _, err = s.Take("T", previous.Revision); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, true))
	if _, err = s.Take("T", r.Revision); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	if len(inspect().Attempts) != 0 {
		t.Fatal("failed take recorded work")
	}
	must(s.Pause(p.Manager, false))
	other, err := work.Open(p)
	must(err)
	defer other.Close()
	type result struct {
		a   work.Assignment
		err error
	}
	ready := make(chan struct{})
	results := make(chan result, 2)
	for _, client := range []*work.Store{s, other} {
		go func() { <-ready; a, err := client.Take("T", r.Revision); results <- result{a, err} }()
	}
	close(ready)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	must(win.err)
	if !errors.Is(lose.err, work.ErrOwned) || win.a.Order.Goal != d.Goal || win.a.Order.Title != "Load" || len(win.a.Order.Planned.Coverage) != 2 {
		t.Fatal(win, lose)
	}
	// A failed checkout must return a planned ticket to its prior state,
	// without leaving coverage rows or letting a stale failure undo its retry.
	must(s.WorkerNotStarted(win.a))
	if _, err = work.Stage(p, "read", read.Output); !errors.Is(err, work.ErrStale) {
		t.Fatal("stranded stage", err)
	}
	retry, err := other.Take("T", r.Revision)
	must(err)
	if err = s.WorkerNotStarted(win.a); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("withdrew later assignment", err)
	}
	win.a = retry
	must(s.MayRun(win.a.Attempt))
	if _, err = s.Take("I", i.Revision); !errors.Is(err, work.ErrCapacity) {
		t.Fatal(err)
	}
	for _, ref := range []work.StageRef{{Stage: "read", Revision: read.Output}, {Stage: "edit", Revision: edit.Output}} {
		v, err := work.Stage(p, ref.Stage, ref.Revision)
		must(err)
		if !v.Current || len(v.Tickets) != 1 || v.Tickets[0].Order.Ticket != "T" || len(v.Tickets[0].Attempts) != 1 || v.Acceptance != nil {
			t.Fatal(v)
		}
	}
	reader.Previous = owner.Revision
	reader.Tickets[0].Description = "replace started work"
	if _, err = s.RecordPlan(planner, reader); err == nil {
		t.Fatal("changed started work")
	}
	reader.Tickets[0].Description = "Read text"
	// An order stands or falls with its own ticket. If any edit of the plan
	// made it stale, every new ticket would send the planner back to redo
	// orders that did not change.
	reader.Tickets = append(reader.Tickets, work.PlannedTicket{Ticket: "N", Stage: "read", Title: "Name", Description: "Name the note", Size: "small"})
	more, err := s.RecordPlan(planner, reader)
	must(err)
	if _, err = s.Take("I", i.Revision); !errors.Is(err, work.ErrCapacity) {
		t.Fatal("another ticket made the order stale", err)
	}
	reader.Previous, reader.Tickets = more.Revision, reader.Tickets[:2]
	reader.Tickets[1].Description = "Index another field"
	updated, err := s.RecordPlan(planner, reader)
	must(err)
	must(s.MayRun(win.a.Attempt))
	if _, err = s.Take("I", i.Revision); !errors.Is(err, work.ErrStale) {
		t.Fatal("stale detail", err)
	}
	independent.Previous = i.Revision
	independent.Plans = []string{updated.Revision}
	_, err = s.Detail(planner, independent)
	must(err)
	d.Plans = []string{updated.Revision, shared.Revision}
	if err = s.Release(p.Manager, work.Release{Stage: "edit", Revision: edit.Output, Review: "trial"}); err == nil {
		t.Fatal("prepared release hid a normal stage")
	}
	must(s.Release(p.Manager, work.Release{Stage: "edit", Revision: "other", Review: "trial"}))
	d.Previous = r.Revision
	d.Goal = "change started work"
	if _, err = s.Detail(planner, d); !errors.Is(err, work.ErrOwned) {
		t.Fatal(err)
	}
	held, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "hold", Reason: "new example", Evidence: "clarify"})
	must(err)
	if err = s.MayRun(win.a.Attempt); !errors.Is(err, work.ErrStale) {
		t.Fatal("held assignment runnable", err)
	}
	if len(inspect().Attempts) != 1 {
		t.Fatal("lost claim")
	}
	released, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: held.Ref, Decision: "release", Reason: "resolved", Evidence: "checked"})
	must(err)
	view, err := work.Stage(p, "edit", edit.Output)
	must(err)
	if view.Current || view.Release.Review != edit.Release || len(view.Tickets) != 1 {
		t.Fatal("old review became current", view)
	}
	decision := work.ImpactReview{Plan: shared.Revision, Previous: edit.Release, Orders: map[string]string{"T": r.Revision}, Evidence: "same editing criteria and exact order"}
	if _, err = s.ConfirmImpact(p.Manager, decision); err == nil {
		t.Fatal("no rechecked plan")
	}
	editor.Release = released.Ref
	must(s.AssignPlanning(editor.PlanningRequest))
	editor.Previous = shared.Revision
	editor.Shared[0].Plan = updated.Revision
	fresh, err := s.RecordPlan(planner, editor)
	must(err)
	if err = s.MayRun(win.a.Attempt); err == nil {
		t.Fatal("planner restored authority")
	}
	decision.Plan = fresh.Revision
	if _, err = s.ConfirmImpact(planner, decision); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	decision.Orders["T"] = previous.Revision
	if _, err = s.ConfirmImpact(p.Manager, decision); !errors.Is(err, work.ErrStale) {
		t.Fatal("wrong detail", err)
	}
	decision.Orders["T"] = r.Revision
	must(s.Pause(p.Manager, true))
	if _, err = s.ConfirmImpact(p.Manager, decision); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	ref, err := s.ConfirmImpact(p.Manager, decision)
	must(err)
	must(s.MayRun(win.a.Attempt))
	view, err = work.Stage(p, "edit", edit.Output)
	must(err)
	if !view.Current || view.Release.Review != released.Ref || view.ImpactReview != ref || view.Tickets[0].Attempts[0].Started != win.a.Started || len(inspect().Attempts) != 1 {
		t.Fatal("lost claim or decision", view)
	}
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: released.Ref, Decision: "hold", Reason: "new example", Evidence: "question"})
	must(err)
	replay, err := s.ConfirmImpact(p.Manager, decision)
	must(err)
	if replay != ref || s.MayRun(win.a.Attempt) == nil {
		t.Fatal("replay reinstated obsolete permission")
	}
}
