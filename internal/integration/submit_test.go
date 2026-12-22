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
	_, err = s.Take("U", "v")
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
}
