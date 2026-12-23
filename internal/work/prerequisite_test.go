package work_test

import (
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestAcceptedPrerequisiteAfterRecheck(t *testing.T) {
	p, s, _, _, _, _, _, output := offeredStages(t,
		work.FunctionalStage{Stage: "read", Criteria: "preserve lines"},
		work.FunctionalStage{Stage: "edit", Criteria: "preserve conflict", Requires: []string{"read"}})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv, err := work.Inspect(p)
	must(err)
	coord := project.Session{Home: p.Manager.Home, ID: "coordinator"}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	c, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(c, coord))
	must(s.SetAllowance(p.Manager, *inv.Entry, "fixture", 1))
	review := func(previous, decision string) string {
		r, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: output.Output, Assignment: output.PlanningJob, Previous: previous, Decision: decision, Reason: "check edit", Evidence: "same reader"})
		must(err)
		return r.Ref
	}
	first := review("", "release")
	plan := work.ImplementationPlan{PlanningRequest: work.PlanningRequest{Job: output.PlanningJob, Output: output.Output, Release: first}, Tickets: []work.PlannedTicket{
		{Ticket: "A", Stage: "read", Title: "Load", Description: "Read text", Size: "small"},
		{Ticket: "B", Stage: "edit", Title: "Edit", Description: "Edit text", Size: "small"},
	}}
	start, err := s.TakeFirstPlanning(plan.PlanningRequest, t.TempDir())
	must(err)
	must(s.AttachInitial(start, planner))
	initial, err := s.RecordPlan(planner, plan)
	must(err)
	d := work.TicketDetail{Ticket: "A", Plans: []string{initial.Revision}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"}
	order, err := s.Detail(planner, d)
	must(err)
	a, err := s.Take("A", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker"}}))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "test"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(a.Attempt)
	must(err)
	must(s.Observe(a.Attempt, work.Observation{Base: "base", QueueID: "queue", Combined: "merge", Evidence: "check"}))
	ref := work.StageRef{Stage: "read", Revision: output.Output}
	original, err := s.Assess(coord, work.StageAssessment{StageRef: ref, IntegratedVersion: "merge", Evidence: "read proof"}, work.Coverage{Version: "merge", Publications: map[string]string{"A": "merge"}})
	must(err)
	plan.Release = review(review(first, "hold"), "release")
	plan.Previous = initial.Revision
	must(s.AssignPlanning(plan.PlanningRequest))
	// Released again, the design needs the planner's comparison and then the
	// manager's word for what rests on the earlier release. Nobody else would
	// notice that the dependent work never starts.
	confirm := func(want string) {
		t.Helper()
		handed, err := s.HandedIn()
		must(err)
		var got string
		for _, h := range handed {
			if h.Kind == work.Confirm {
				got = h.Subject
			}
		}
		if got != want {
			t.Fatalf("to confirm %q, want %q", got, want)
		}
	}
	confirm("")
	latest, err := s.RecordPlan(planner, plan)
	must(err)
	confirm("stage read")
	d.Ticket, d.Plans = "B", []string{latest.Revision}
	d.RequiresStages = []work.StageRef{{Stage: "read", Revision: "wrong"}}
	if _, err = s.Detail(planner, d); !errors.Is(err, work.ErrDependency) {
		t.Fatal("wrong prerequisite", err)
	}
	d.RequiresStages = nil
	b, err := s.Detail(planner, d)
	must(err)
	if _, err = s.Take("B", b.Revision); !errors.Is(err, work.ErrDependency) {
		t.Fatal("implicit renewal", err)
	}
	confirmation := work.ImpactReview{Plan: latest.Revision, Previous: first, Evidence: "unaffected reader", Prerequisites: map[string]string{"read": "wrong"}}
	if _, err = s.ConfirmImpact(p.Manager, confirmation); !errors.Is(err, work.ErrStale) {
		t.Fatal("wrong publication", err)
	}
	confirmation.Prerequisites["read"] = "merge"
	if _, err = s.ConfirmImpact(coord, confirmation); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("wrong authority", err)
	}
	confirmed, err := s.ConfirmImpact(p.Manager, confirmation)
	must(err)
	confirm("")
	run, err := s.Take("B", b.Revision)
	must(err)
	if len(run.Order.RequiresStages) != 1 || run.Order.RequiresStages[0] != ref {
		t.Fatal(run.Order)
	}
	must(s.WorkerNotStarted(run))
	view, err := work.Stage(p, "read", ref.Revision)
	must(err)
	if view.Release.Review != first || *view.Acceptance != original || view.PrerequisiteReview != confirmed || view.Current {
		t.Fatal(view)
	}
	review(plan.Release, "hold")
	again, err := s.ConfirmImpact(p.Manager, confirmation)
	must(err)
	if again != confirmed {
		t.Fatal(again)
	}
	if _, err = s.Take("B", b.Revision); !errors.Is(err, work.ErrStale) {
		t.Fatal("replay restored release", err)
	}
}
