package integration_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/work"
)

func TestLostSubmitReply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	must(s.AuthorizePrepared(manager, "fixture", 1))
	must(s.Release(manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	must(s.Release(manager, work.Release{Stage: "later", Revision: "v", Review: "fixture"}))
	order := work.Order{Stage: "s", Revision: "v", Title: "change", Goal: "goal", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}
	for _, id := range []string{"T", "U", "V", "dependent"} {
		if id != "T" {
			order.Stage = "later"
		}
		order.Ticket = id
		if id == "dependent" {
			order.Requires = []string{"T"}
		}
		must(s.Prepare(manager, order))
	}
	a, err := s.Take("T", "v")
	must(err)
	target := work.Target{Attempt: a.Attempt, Session: project.Session{Home: home, ID: "worker"}, Root: filepath.Join(home, "absent"), Base: "base"}
	must(s.Attach(target))
	sub := work.Submission{Attempt: a.Attempt, Revision: "Y", Run: "run-original"}
	// Before the first receipt, a blank report must be refused. A concise
	// one must reach the actual check, not a requirement for placeholder text.
	checks := development.GoCheck{Runs: t.TempDir()}
	if _, err = integration.Submit(s, target, checks, sub); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("blank first report reached check", err)
	}
	sub.Report = work.Report{Changes: "edit", Verification: "pass"}
	if _, err = integration.Submit(s, target, checks, sub); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("concise first report did not reach missing check", err)
	}
	// The transaction committed but its caller never received the reply.
	original, err := s.Record(sub, "change.go")
	must(err)
	must(s.Close())
	s, err = work.Open(p)
	must(err)
	defer s.Close()
	u, err := s.Take("U", "v")
	must(err)
	replay, err := integration.Submit(s, target, development.GoCheck{}, sub)
	must(err)
	if *replay != *original {
		t.Fatalf("receipt changed: %+v", replay)
	}
	sub.Report.Changes = "another change"
	if _, err = integration.Submit(s, target, development.GoCheck{}, sub); !errors.Is(err, work.ErrChanged) {
		t.Fatalf("conflicting retry: %v", err)
	}
	if _, err = s.Take("V", "v"); !errors.Is(err, work.ErrCapacity) {
		t.Fatalf("slot released twice: %v", err)
	}
	if _, err = s.Take("dependent", "v"); !errors.Is(err, work.ErrDependency) {
		t.Fatalf("submission completed ticket: %v", err)
	}

	// U holds the only ordinary slot when T's integration fails.
	must(s.Pause(manager, true))
	if _, _, err = s.BeginLanding(a.Attempt); !errors.Is(err, work.ErrPaused) {
		t.Fatalf("enqueue on pause: %v", err)
	}
	must(s.Pause(manager, false))
	l, first, err := s.BeginLanding(a.Attempt)
	must(err)
	again, second, err := s.BeginLanding(a.Attempt)
	must(err)
	if !first || second || again.Stream != l.Stream {
		t.Fatal("second enqueue possible")
	}
	if err = s.RecordCause(manager, a.Attempt, "premature"); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("diagnosis before refusal: %v", err)
	}
	must(s.Observe(a.Attempt, work.Observation{Base: "m", Evidence: "conflict paths", Failure: "merge-conflict"}))
	if err = s.RecordCause(target.Session, a.Attempt, "wrong actor"); !errors.Is(err, work.ErrAuthority) {
		t.Fatalf("unauthorized diagnosis: %v", err)
	}
	must(s.Pause(manager, true))
	must(s.RecordCause(manager, a.Attempt, "fixture investigation"))
	must(s.RecordCause(manager, a.Attempt, "fixture investigation"))
	if _, _, err = s.Correct(manager, a.Attempt, "fixture investigation"); !errors.Is(err, work.ErrPaused) {
		t.Fatalf("launched during pause: %v", err)
	}
	must(s.Pause(manager, false))
	if _, _, err = s.Correct(manager, a.Attempt, "different"); !errors.Is(err, work.ErrChanged) {
		t.Fatalf("replaced investigation: %v", err)
	}
	before, err := work.Stage(p, "s", "v")
	must(err)
	attempts := before.Tickets[0].Attempts
	if len(attempts) != 1 || attempts[0].Cause != "fixture investigation" || attempts[0].Investigator != manager.ID || attempts[0].Investigated == "" {
		t.Fatalf("investigation must stand alone: %+v", attempts)
	}
	fix, retained, err := s.Correct(manager, a.Attempt, "fixture investigation")
	must(err)
	target.Number++
	if fix.Number != 2 || retained != target {
		t.Fatal("lost correction identity")
	}
	late := work.Observation{Base: "m", QueueID: "late", Combined: "merge", Evidence: "check"}
	if err = s.Observe(a.Attempt, late); !errors.Is(err, work.ErrChanged) {
		t.Fatalf("late result: %v", err)
	}
	if err = s.Complete(manager, a.Attempt, "late"); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("completed failed attempt: %v", err)
	}
	must(s.Attach(work.Target{Attempt: u.Attempt, Session: project.Session{Home: home, ID: "other"}, Root: home, Base: "base"}))
	_, err = s.Record(work.Submission{Attempt: u.Attempt, Revision: "other", Run: "other"}, "other.go")
	must(err)
	if _, err = s.Take("V", "v"); !errors.Is(err, work.ErrCapacity) {
		t.Fatalf("correction not charged: %v", err)
	}
	_, err = s.Record(work.Submission{Attempt: fix.Attempt, Revision: "fixed", Run: "fix"}, "change.go")
	must(err)
	_, _, err = s.BeginLanding(fix.Attempt)
	must(err)
	must(s.Observe(fix.Attempt, work.Observation{Base: "m", QueueID: "next", Combined: "fixed-merge", Evidence: "pass"}))
	if err = s.Complete(target.Session, fix.Attempt, "worker report"); !errors.Is(err, work.ErrAuthority) {
		t.Fatalf("worker completed ticket: %v", err)
	}
	if _, err = s.Take("dependent", "v"); !errors.Is(err, work.ErrDependency) {
		t.Fatalf("unauthorized completion released dependency: %v", err)
	}
	must(s.Complete(manager, fix.Attempt, "observed on main"))
	view, err := work.Stage(p, "s", "v")
	must(err)
	if !view.Current || len(view.Tickets) != 1 || view.Tickets[0].Order.Ticket != "T" {
		t.Fatalf("unexpected stage: %+v", view)
	}
	corrected := view.Tickets[0]
	if corrected.CompletionEvidence != "observed on main" || len(corrected.Attempts) != 2 || corrected.Attempts[0].Observation.Failure != "merge-conflict" || corrected.Attempts[0].Cause != "fixture investigation" || corrected.Attempts[1].Observation.Combined != "fixed-merge" || corrected.Attempts[1].Submission.Revision != "fixed" {
		t.Fatalf("lost correction history: %+v", corrected)
	}
	t.Run("stage acceptance", func(t *testing.T) {
		checkAcceptance(t, p, s, manager, target.Session, order, view)
	})
}

func checkAcceptance(t *testing.T, p project.Project, s *work.Store, manager, worker project.Session, order work.Order, view work.StageEvidence) {
	home := manager.Home
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Ticket completion is sufficient for a ticket prerequisite only.
	dep, err := s.Take("dependent", "v")
	must(err)
	must(s.Attach(work.Target{Attempt: dep.Attempt, Session: project.Session{Home: home, ID: "dependent"}, Root: home, Base: "base"}))
	_, err = s.Record(work.Submission{Attempt: dep.Attempt, Revision: "dependent", Run: "checked"}, "dependent.go")
	must(err)
	order.Ticket = "stage-dependent"
	order.RequiresStages = []work.StageRef{{Stage: "s", Revision: "v"}}
	must(s.Prepare(manager, order))
	if _, err = s.Take(order.Ticket, "v"); !errors.Is(err, work.ErrDependency) || view.Acceptance != nil || len(view.RequiredReviews) != 0 {
		t.Fatal("premature stage release", err, view)
	}
	aStage := work.Assessment{StageRef: order.RequiresStages[0], IntegratedVersion: "fixed-merge", Criteria: "fixture criteria", Assessor: "assisted fixture"}
	coverage := work.Coverage{Version: "fixed-merge", Publications: map[string]string{"T": "fixed-merge"}}
	if err = s.AcceptPrepared(manager, aStage, coverage); err == nil {
		t.Fatal("accepted missing evidence")
	}
	aStage.Evidence = "observed integrated capability"
	if err = s.AcceptPrepared(worker, aStage, coverage); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("worker accepted stage", err)
	}
	if err = s.AcceptPrepared(manager, aStage, work.Coverage{Version: "fixed-merge", Publications: map[string]string{"T": "wrong"}}); err == nil {
		t.Fatal("accepted different publication")
	}
	must(s.AcceptPrepared(manager, aStage, coverage))
	must(s.AcceptPrepared(manager, aStage, coverage))
	view, err = work.Stage(p, "s", "v")
	must(err)
	if view.Acceptance == nil || view.Acceptance.Assessment != aStage || view.Acceptance.Relay != manager || len(view.RequiredReviews) != 2 || view.RequiredReviews[0] != "functional-qa" || view.RequiredReviews[1] != "code-review" {
		t.Fatal(view)
	}
	changed := aStage
	changed.Evidence = "different"
	if err = s.AcceptPrepared(manager, changed, coverage); !errors.Is(err, work.ErrChanged) {
		t.Fatal("changed acceptance", err)
	}
	fixOrder := order
	fixOrder.Ticket = "new-fix"
	fixOrder.Stage = "s"
	fixOrder.RequiresStages = nil
	if err = s.Prepare(manager, fixOrder); err == nil {
		t.Fatal("expanded an already assessed release")
	}
	fixOrder.PostAcceptance = &work.Correction{Finding: "issue", Reviewer: "QA"}
	if err = s.Prepare(manager, fixOrder); err == nil {
		t.Fatal("no closing condition")
	}
	fixOrder.PostAcceptance.ClosingCondition = "observed on main"
	must(s.Prepare(manager, fixOrder))
	must(s.Prepare(manager, fixOrder))
	after, err := work.Stage(p, "s", "v")
	must(err)
	if len(after.Tickets) != 1 || len(after.PostAcceptance) != 1 || after.PostAcceptance[0].Order.Ticket != fixOrder.Ticket || after.Acceptance == nil || *after.Acceptance != *view.Acceptance {
		t.Fatal("fix changed original assessment", after)
	}
	downstream, err := s.Take(order.Ticket, "v")
	must(err)
	replacement := work.Release{Stage: "s", Revision: "v2", Previous: "v", Review: "subsequent change"}
	if err = s.Release(manager, replacement); err == nil || !strings.Contains(err.Error(), order.Ticket) {
		t.Fatal("no impact report on started dependent", err)
	}
	must(s.Release(manager, work.Release{Stage: "separate", Revision: "revision", Review: "independent"}))
	must(s.Attach(work.Target{Attempt: downstream.Attempt, Session: project.Session{Home: home, ID: "later"}, Root: home, Base: "base"}))
	_, err = s.Record(work.Submission{Attempt: downstream.Attempt, Revision: "later revision", Run: "later check"}, "downstream.go")
	must(err)
	_, _, err = s.BeginLanding(downstream.Attempt)
	must(err)
	must(s.Observe(downstream.Attempt, work.Observation{Base: "fixed-merge", QueueID: "later", Combined: "later-merge", Evidence: "checked"}))
	must(s.Complete(manager, downstream.Attempt, "verified downstream"))
	must(s.Release(manager, replacement))
	old, err := work.Stage(p, "s", "v")
	must(err)
	if old.Current || old.Acceptance == nil || old.Acceptance.Accepted != view.Acceptance.Accepted {
		t.Fatal("lost historical judgment", old)
	}
	order.Ticket = "requires-old-stage"
	must(s.Prepare(manager, order))
	if _, err = s.Take(order.Ticket, "v"); !errors.Is(err, work.ErrStale) {
		t.Fatal("superseded acceptance released new work", err)
	}
}
