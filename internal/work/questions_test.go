package work_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestReplyBelongsToOneWaitingAssignment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	must(s.AuthorizePrepared(manager, "fixture", 1))
	must(s.Release(manager, work.Release{Stage: "s", Revision: "v", Review: "fixture"}))
	for _, id := range []string{"T", "U"} {
		must(s.Prepare(manager, work.Order{Stage: "s", Revision: "v", Ticket: id, Title: "change", Goal: "fix", Size: "small", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"}))
	}
	a, err := s.Take("T", "v")
	must(err)
	worker := work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "implementer"}, Root: root, Base: "base"}
	must(s.Attach(worker))
	ref := work.QuestionRef{Attempt: a.Attempt, Key: "intent"}
	must(s.Ask(worker, ref.Key, json.RawMessage(`{"subject":"intent"}`)))
	must(s.MayRun(a.Attempt)) // Merely asking never blocks the ticket.
	if err = s.Answer(worker.Session, ref, "forged"); !errors.Is(err, work.ErrAuthority) {
		t.Fatalf("unverified answer: %v", err)
	}
	must(s.Answer(manager, ref, "reply before wait"))
	must(s.Wait(worker, ref.Key))
	must(s.Pause(manager, true))
	if _, err = s.TakeReply(worker); !errors.Is(err, work.ErrPaused) {
		t.Fatalf("paused wake: %v", err)
	}
	must(s.Pause(manager, false))
	if _, err = s.Take("U", "v"); !errors.Is(err, work.ErrCapacity) {
		t.Fatalf("lost charge while waiting: %v", err)
	}
	if _, err = s.Record(work.Submission{Attempt: a.Attempt}, "change"); !errors.Is(err, work.ErrWaiting) {
		t.Fatalf("submitted while waiting: %v", err)
	}
	other := worker
	other.Session.ID = "other"
	if _, err = s.TakeReply(other); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("other worker took answer: %v", err)
	}
	reopened, err := work.Open(p)
	must(err)
	defer reopened.Close()
	q, err := reopened.TakeReply(worker)
	must(err)
	if q.QuestionRef != ref || q.Answer != "reply before wait" || *q.Relay != manager {
		t.Fatal(q)
	}
	must(s.Answer(manager, ref, q.Answer))
	if _, err = s.TakeReply(worker); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("duplicate answer wake: %v", err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.Attempts[0].Unconfirmed) != 1 {
		t.Fatal("uncertain send not visible")
	}
	must(s.Delivered(ref, worker.Session))
	must(s.Ask(worker, "later", json.RawMessage(`{"subject":"scope"}`)))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "result"}, "change")
	must(err)
	ref.Key = "later"
	if err = s.Answer(manager, ref, "late"); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("answered superseded assignment: %v", err)
	}
}
