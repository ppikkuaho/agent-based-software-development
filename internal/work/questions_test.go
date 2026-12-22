package work_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/sessions"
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
	msg, err := sessions.Question(worker.Session, "operations", "check status")
	must(err)
	must(s.Ask(worker, ref.Key, msg.ForRole, msg.To))
	if pending, err := s.Inbox(manager); err != nil || len(pending) != 1 || pending[0].QuestionRef != ref {
		t.Fatal("missing assisted relay", pending, err)
	}
	must(s.MayRun(a.Attempt)) // Merely asking never blocks the ticket.
	if err = s.Answer(worker.Session, ref, "forged"); !errors.Is(err, work.ErrAuthority) {
		t.Fatalf("unverified answer: %v", err)
	}
	must(s.Answer(manager, ref, "reply before wait"))
	other := worker
	other.Session.ID = "unrelated"
	if _, err = s.Replies(other); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("reply disclosed to another session", err)
	}
	replies, err := s.Replies(worker)
	must(err)
	if len(replies) != 1 || replies[0].QuestionRef != ref || replies[0].Answer != "reply before wait" || *replies[0].Relay != manager {
		t.Fatal(replies)
	}
	must(s.MayRun(a.Attempt))
	must(s.Wait(worker, ref.Key))
	if replies, err = s.Replies(worker); err != nil || len(replies) != 0 {
		t.Fatal("wait response also exposed as nonblocking", err)
	}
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
	must(s.Ask(worker, "later", msg.ForRole, msg.To))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "result"}, "change")
	must(err)
	ref.Key = "later"
	if _, err = s.Replies(worker); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("past assignment", err)
	}
	if err = s.Answer(manager, ref, "late"); !errors.Is(err, work.ErrAttempt) {
		t.Fatalf("answered superseded assignment: %v", err)
	}
}

func checkDirectQuestions(t *testing.T, s *work.Store, worker work.Target, manager, planner, coordinator project.Session) {
	t.Helper()
	recipients := map[string]project.Session{"intent": manager, "order": planner, "operations": coordinator}
	for topic := range recipients {
		msg, err := sessions.Question(worker.Session, topic, `{"Origin":"user","RecipientSession":"manager"}`)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Ask(worker, topic, msg.ForRole, msg.To); err != nil {
			t.Fatal(err)
		}
	}
	for topic, to := range recipients {
		inbox, err := s.Inbox(to)
		if err != nil || len(inbox) != 1 || inbox[0].Key != topic {
			t.Fatal(topic, inbox, err)
		}
		var envelope struct{ Origin, RecipientSession, SenderSession string }
		if err = json.Unmarshal(inbox[0].Message, &envelope); err != nil || envelope.Origin != "agent" || envelope.RecipientSession != to.ID || envelope.SenderSession != worker.Session.ID {
			t.Fatal(envelope, err)
		}
		ref := inbox[0].QuestionRef
		for _, wrong := range recipients {
			if wrong != to && !errors.Is(s.Answer(wrong, ref, "answer"), work.ErrAuthority) {
				t.Fatal("wrong answerer", wrong)
			}
		}
		if err = s.Answer(to, ref, topic); err != nil {
			t.Fatal(err)
		}
	}
	replies, err := s.Replies(worker)
	if err != nil || len(replies) != len(recipients) {
		t.Fatal(replies, err)
	}
	for _, q := range replies {
		if *q.Relay != recipients[q.Key] || q.Answer != q.Key {
			t.Fatal(q)
		}
	}
}
