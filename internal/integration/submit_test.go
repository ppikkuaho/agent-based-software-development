package integration_test

import (
	"errors"
	"path/filepath"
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
	order := work.Order{Stage: "s", Revision: "v", Title: "change", Goal: "goal", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}
	for _, id := range []string{"T", "U", "V", "dependent"} {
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
	sub := work.Submission{Attempt: a.Attempt, Revision: "Y", Run: "run-original", Report: work.Report{Changes: "edit", Verification: "pass", Tests: "none", Refactoring: "none", Limits: "fixture", OpenIssues: "none"}}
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
	must(s.Observe(a.Attempt, work.Observation{Base: "m", Evidence: "conflict paths", Failure: "merge-conflict"}))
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
	if !view.Current || len(view.Tickets) != 4 || view.Tickets[0].Order.Ticket != "T" {
		t.Fatalf("unexpected stage: %+v", view)
	}
	corrected := view.Tickets[0]
	if corrected.CompletionEvidence != "observed on main" || len(corrected.Attempts) != 2 || corrected.Attempts[0].Observation.Failure != "merge-conflict" || corrected.Attempts[0].Cause != "fixture investigation" || corrected.Attempts[1].Observation.Combined != "fixed-merge" || corrected.Attempts[1].Submission.Revision != "fixed" {
		t.Fatalf("lost correction history: %+v", corrected)
	}
	_, err = s.Take("dependent", "v")
	must(err)
}
