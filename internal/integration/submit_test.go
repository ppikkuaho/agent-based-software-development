package integration_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gui2/internal/development"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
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
	order, orders := worktest.Production(t, p, s, 1), map[string]string{}
	for _, id := range []string{"T", "U", "V"} {
		orders[id] = order(id)
	}
	a, err := s.Take("T", orders["T"])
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
	u, err := s.Take("U", orders["U"])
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
	if _, err = s.Take("V", orders["V"]); !errors.Is(err, work.ErrCapacity) {
		t.Fatalf("slot released twice: %v", err)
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
	if _, err = s.Correct(manager, a.Attempt, "fixture investigation"); !errors.Is(err, work.ErrPaused) {
		t.Fatalf("launched during pause: %v", err)
	}
	must(s.Pause(manager, false))
	if _, err = s.Correct(manager, a.Attempt, "different"); !errors.Is(err, work.ErrChanged) {
		t.Fatalf("replaced investigation: %v", err)
	}
	before, err := work.Stage(p, a.Order.Stage, a.Order.Revision)
	must(err)
	attempts := before.Tickets[0].Attempts
	if before.Tickets[0].CompletionEvidence != "" || len(attempts) != 1 || attempts[0].Cause != "fixture investigation" || attempts[0].Investigator != manager.ID || attempts[0].Investigated == "" {
		t.Fatalf("investigation must stand alone: %+v", attempts)
	}
	fix, err := s.Correct(manager, a.Attempt, "fixture investigation")
	must(err)
	target.Number++
	if fix.Number != 2 || fix != target {
		t.Fatal("lost correction identity")
	}
	late := work.Observation{Base: "m", QueueID: "late", Combined: "merge", Evidence: "check"}
	if err = s.Observe(a.Attempt, late); !errors.Is(err, work.ErrChanged) {
		t.Fatalf("late result: %v", err)
	}
	must(s.Attach(work.Target{Attempt: u.Attempt, Session: project.Session{Home: home, ID: "other"}, Root: home, Base: "base"}))
	_, err = s.Record(work.Submission{Attempt: u.Attempt, Revision: "other", Run: "other"}, "other.go")
	must(err)
	if _, err = s.Take("V", orders["V"]); !errors.Is(err, work.ErrCapacity) {
		t.Fatalf("correction not charged: %v", err)
	}
	_, err = s.Record(work.Submission{Attempt: fix.Attempt, Revision: "fixed", Run: "fix"}, "change.go")
	must(err)
	_, _, err = s.BeginLanding(fix.Attempt)
	must(err)
	must(s.Observe(fix.Attempt, work.Observation{Base: "m", QueueID: "next", Combined: "fixed-merge", Evidence: "pass"}))
	view, err := work.Stage(p, a.Order.Stage, a.Order.Revision)
	must(err)
	if !view.Current || len(view.Tickets) != 1 || view.Tickets[0].Order.Ticket != "T" {
		t.Fatalf("unexpected stage: %+v", view)
	}
	corrected := view.Tickets[0]
	if corrected.CompletionEvidence != "on main at fixed-merge" || len(corrected.Attempts) != 2 || corrected.Attempts[0].Observation.Failure != "merge-conflict" || corrected.Attempts[0].Cause != "fixture investigation" || corrected.Attempts[1].Observation.Combined != "fixed-merge" || corrected.Attempts[1].Submission.Revision != "fixed" {
		t.Fatalf("lost correction history: %+v", corrected)
	}
}
