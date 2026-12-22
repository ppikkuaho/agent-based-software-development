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
