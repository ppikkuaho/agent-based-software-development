package work_test

import (
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestPlannerContinuesOnlyOnConfirmedSession(t *testing.T) {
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
	if _, err = s.PlannerTarget(); !errors.Is(err, work.ErrReserved) {
		t.Fatal("no plan yet", err)
	}
	plan := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	_, err = s.RecordPlan(planner, plan)
	must(err)
	prior, err := s.PlannerTarget()
	must(err)
	wrong := prior
	wrong.Session.ID = "other"
	if _, err = s.TakeNextPlanning(wrong, edit, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, true))
	if _, err = s.TakeNextPlanning(prior, edit, t.TempDir()); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	failed, err := s.TakeNextPlanning(prior, edit, t.TempDir())
	must(err)
	must(s.NotStarted(failed, "exec failed"))
	second, err := s.TakeNextPlanning(prior, edit, t.TempDir())
	must(err)
	other, err := work.Open(p)
	must(err)
	defer other.Close()
	if _, err = other.TakeNextPlanning(prior, edit, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("ambiguous wake repeated", err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 2 || !inv.PlannerAssignments[1].RecallPending {
		t.Fatal(inv)
	}
	if err = s.AttachInitial(second, wrong.Session); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	plan.PlanningRequest = edit
	plan.Tickets = []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Edit", Description: "Edit text", Size: "small", Requires: []string{"T"}}}
	if _, err = s.RecordPlan(planner, plan); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("unconfirmed resume", err)
	}
	must(s.AttachInitial(second, planner))
	if err = s.NotStarted(second, "late"); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	_, err = s.RecordPlan(planner, plan)
	must(err)
	target, err := other.PlannerTarget()
	must(err)
	if target.Session != planner || target.Evidence == prior.Evidence {
		t.Fatal(target)
	}
	if _, err = other.TakeNextPlanning(prior, edit, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal("stale caller", err)
	}
	inv, err = work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 2 || inv.PlannerAssignments[1].RecallPending || inv.PlannerAssignments[1].Plan == nil {
		t.Fatal(inv)
	}
}

func TestPlannerRechecksReapprovedOutput(t *testing.T) {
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
	old := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	receipt, err := s.RecordPlan(planner, old)
	must(err)
	target, err := s.PlannerTarget()
	must(err)
	hold, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: read.Release, Decision: "hold", Reason: "clarify", Evidence: "line breaks"})
	must(err)
	if _, err = s.TakeNextPlanning(target, read, t.TempDir()); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	release, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "resolved", Evidence: "CRLF"})
	must(err)
	next := read
	next.Release = release.Ref
	input, err := s.PlannerInput(next)
	must(err)
	if input.PreviousPlan != receipt.Revision {
		t.Fatal(input)
	}
	late := old
	late.Previous = receipt.Revision
	late.Alignment = "obsolete amendment before recall"
	if _, err = s.RecordPlan(planner, late); !errors.Is(err, work.ErrStale) {
		t.Fatal("obsolete amendment displaced prepared revision", err)
	}
	if _, err = s.TakeNextPlanning(target, next, target.Evidence); !errors.Is(err, work.ErrReserved) {
		t.Fatal(err)
	}
	failed, err := s.TakeNextPlanning(target, next, t.TempDir())
	must(err)
	must(s.NotStarted(failed, "exec failed"))
	wake, err := s.TakeNextPlanning(target, next, t.TempDir())
	must(err)
	checked := old
	checked.PlanningRequest = next
	checked.Previous = receipt.Revision
	checked.Alignment = "checked CRLF"
	if _, err = s.RecordPlan(planner, checked); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	must(s.AttachInitial(wake, planner))
	again, err := s.RecordPlan(planner, old)
	must(err)
	if again != receipt {
		t.Fatal(again)
	}
	if _, err = s.PlannerTarget(); !errors.Is(err, work.ErrReserved) {
		t.Fatal("old plan cleared recheck", err)
	}
	wrong := checked
	wrong.Release = read.Release
	if _, err = s.RecordPlan(planner, wrong); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 1 || !inv.PlannerAssignments[0].RecheckPending || !inv.PlannerAssignments[0].NeedsImpactReview {
		t.Fatal(inv)
	}
	current, err := s.RecordPlan(planner, checked)
	must(err)
	inv, err = work.Inspect(p)
	must(err)
	if len(inv.PlannerAssignments) != 1 || inv.PlannerAssignments[0].NeedsImpactReview || inv.PlannerAssignments[0].RecheckPending || *inv.PlannerAssignments[0].Plan != current {
		t.Fatal(inv)
	}
	ready, err := s.PlannerTarget()
	must(err)
	if _, err = s.TakeNextPlanning(ready, next, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal(err)
	}
	// A later detail request uses the new approval but cannot masquerade
	// as another planning assignment or displace the completed recheck.
	need := work.DetailNeed{Key: "reader-supply", Plan: current.Revision, Amount: "one independent change", Reason: "new capacity"}
	call, err := s.PrepareDetailTurn(need)
	must(err)
	_, ids := call.Input()
	if len(ids) != 1 || ids[0] != "T" {
		t.Fatal(ids)
	}
	must(s.Pause(p.Manager, true))
	if _, err = s.TakeDetailTurn(ready, call, t.TempDir()); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	pending, err := s.TakeDetailTurn(ready, call, t.TempDir())
	must(err)
	if _, err = s.PlannerTarget(); !errors.Is(err, work.ErrReserved) {
		t.Fatal("unknown detail recall", err)
	}
	detail := work.TicketDetail{Ticket: "T", Plans: []string{current.Revision}, Goal: "show note", Boundaries: "reader", Sources: "interface", Verification: "show original"}
	if _, err = s.Detail(planner, detail); !errors.Is(err, work.ErrReserved) {
		t.Fatal("answered before confirming the planner", err)
	}
	must(s.NotStarted(pending, "failed exec"))
	pending, err = s.TakeDetailTurn(ready, call, t.TempDir())
	must(err)
	if err = s.AttachInitial(pending, p.Manager); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	must(s.AttachInitial(pending, planner))
	ready, err = s.PlannerTarget()
	must(err)
	if _, err = s.TakeDetailTurn(ready, call, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("duplicate need", err)
	}
	if err = s.Exhausted(p.Manager, need.Key, "none"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	must(s.Exhausted(planner, need.Key, "awaiting file interface"))
	must(s.Exhausted(planner, need.Key, "awaiting file interface"))
	if _, err = s.TakeDetailTurn(ready, call, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("repeated resolved need", err)
	}
	need.Key = "reader-interface-ready"
	need.Reason = "file interface available"
	call, err = s.PrepareDetailTurn(need)
	must(err)
	pending, err = s.TakeDetailTurn(ready, call, t.TempDir())
	must(err)
	must(s.AttachInitial(pending, planner))
	// A narrative edit while preparing the requested order must not lose
	// the need or permit a second recall for the same outstanding work.
	checked.Previous, checked.Parallel = current.Revision, "None."
	current, err = s.RecordPlan(planner, checked)
	must(err)
	ready, err = s.PlannerTarget()
	must(err)
	againNeed := need
	againNeed.Key, againNeed.Plan = "duplicate", current.Revision
	duplicate, err := s.PrepareDetailTurn(againNeed)
	must(err)
	if _, err = s.TakeDetailTurn(ready, duplicate, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("repeated outstanding need", err)
	}
	detail.Plans = []string{current.Revision}
	order, err := s.Detail(planner, detail)
	must(err)
	inv, err = work.Inspect(p)
	must(err)
	assignment := inv.PlannerAssignments[0]
	if len(inv.PlannerAssignments) != 1 || *assignment.Plan != current || assignment.Release != next.Release || assignment.DetailTurn == nil || assignment.DetailTurn.Detail != order.Revision || assignment.DetailTurn.Key != need.Key || len(inv.Attempts) != 0 {
		t.Fatal(assignment)
	}
	if _, err = s.PrepareDetailTurn(need); !errors.Is(err, work.ErrStale) {
		t.Fatal("detailed order still requested", err)
	}
	ready, err = s.PlannerTarget()
	must(err)
	_, err = s.TakeNextPlanning(ready, edit, t.TempDir())
	must(err)
}
