package work_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// An implementer that waits is not reminded, and nobody else would wake it. So
// whatever it takes from an agent after its question has to end the wait, also
// a message that crossed with it, and a notice from GUI 2 must not.
func TestNewsFromAnAgentEndsAWait(t *testing.T) {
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
	send := func(from project.Session, to string, reply int64, text string) work.Message {
		t.Helper()
		m, err := s.Send(from, to, reply, text)
		must(err)
		return m
	}
	accept := func(to project.Session, want ...int64) {
		t.Helper()
		var got []int64
		held, err := s.Pending(to)
		must(err)
		for _, m := range held {
			got = append(got, m.ID)
		}
		if len(got) != len(want) {
			t.Fatal("pending", got, "want", want)
		}
		must(s.Accept(to, want))
	}
	crossing := send(manager, "T/1", 0, "the fixture moved")
	question := send(worker.Session, "manager", 0, "which bound applies?")
	must(s.MayRun(a.Attempt)) // Asking alone holds nothing.
	accept(manager, question.ID)
	if _, err = s.Wait(worker, question.ID+1); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("waited on a message it did not send", err)
	}
	if open, err := s.Wait(worker, question.ID); err != nil || !open {
		t.Fatal(open, err)
	}
	must(s.Pause(manager, true))
	if held, err := s.Pending(worker.Session); err != nil || len(held) != 0 {
		t.Fatal("paused project delivered input", held, err)
	}
	if sent, err := s.Sent(manager); err != nil || sent[0].Problem != "project paused" {
		t.Fatal("sender cannot see why input is held", sent, err)
	}
	must(s.Pause(manager, false))
	waits := func(want int64) {
		t.Helper()
		if got, err := s.Waiting(a.Attempt); err != nil || got != want {
			t.Fatal("waits for", got, "want", want, err)
		}
		must(s.MayRun(a.Attempt)) // It can check and submit all the same.
	}
	waits(question.ID) // Sending is not receiving.
	if _, err = s.Take("U", "v"); !errors.Is(err, work.ErrCapacity) {
		t.Fatal("lost charge while waiting", err)
	}
	_, err = s.Tell(worker.Session, "checked run", "your check has finished")
	must(err)
	notice, err := s.Pending(worker.Session)
	must(err)
	must(s.Accept(worker.Session, []int64{notice[1].ID}))
	waits(question.ID)
	inv, err := work.Inspect(p)
	must(err)
	if inv.Attempts[0].WaitingFor != question.ID {
		t.Fatal(inv.Attempts[0])
	}
	accept(worker.Session, crossing.ID)
	waits(0)
	time.Sleep(2 * time.Millisecond) // What it had before it asked again is no news.
	second := send(worker.Session, "manager", 0, "and the upper one?")
	_, err = s.Wait(worker, second.ID)
	must(err)
	waits(second.ID)
	accept(manager, second.ID)
	reply := send(manager, "", second.ID, "the lower one")
	accept(worker.Session, reply.ID)
	waits(0)
	// GUI 2 repeats its look after every change. The same fact must reach a
	// conversation once, and its notice must not pass for help from an agent.
	for i := range 2 {
		if told, err := s.Tell(worker.Session, "stopped T/1", "you stopped"); err != nil || told != (i == 0) {
			t.Fatal("notice", i, told, err)
		}
	}
	// Whoever waits for a change looks again after each one. A look that finds
	// nothing new must therefore record nothing, or it never ends.
	must(s.Undelivered(worker.Session, "not running"))
	commits, err := s.Commits()
	must(err)
	before, err := commits()
	must(err)
	_, err = s.Tell(worker.Session, "stopped T/1", "you stopped")
	must(err)
	must(s.Undelivered(worker.Session, "not running"))
	_, err = s.Unfinished()
	must(err)
	_, err = s.Ready(nil)
	must(err)
	if after, err := commits(); err != nil || after != before {
		t.Fatal("a repeated look recorded something", before, after, err)
	}
	held, err := s.Pending(worker.Session)
	must(err)
	accept(worker.Session, held[0].ID)
	if heard, err := s.Heard(worker.Session); err != nil || heard != reply.ID {
		t.Fatal("a notice counted as help", heard, err)
	}
	if _, err = s.Send(worker.Session, "", held[0].ID, "thanks"); err == nil {
		t.Fatal("replied to nobody")
	}
	must(s.Pause(manager, true))
	if _, err = s.Tell(worker.Session, "another", "text"); !errors.Is(err, work.ErrPaused) {
		t.Fatal("told during a pause", err)
	}
	must(s.Pause(manager, false))
	if open, err := s.Wait(worker, question.ID); err != nil || open {
		t.Fatal("waiting for an answer it has", open, err)
	}
	// The turn that took the answer ended before the model had read it to the end.
	must(s.GiveBack(worker.Session, []int64{reply.ID}))
	if held, err := s.Pending(worker.Session); err != nil || len(held) != 1 || held[0].ID != reply.ID {
		t.Fatal("not offered again", held, err)
	}
	must(s.GiveBack(manager, []int64{reply.ID})) // It is not the manager's to accept or give back.
	accept(worker.Session, reply.ID)
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "result"}, "change")
	must(err)
	// Advice after submission is conversation. It changes no work.
	late := send(manager, "implementer", 0, "why this bound?")
	accept(worker.Session, late.ID)
	send(worker.Session, "", late.ID, "the order names it")
	if _, err = s.Wait(worker, question.ID); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("late wait held submitted work", err)
	}
	if inv, err = work.Inspect(p); err != nil || len(inv.Attempts) != 1 || inv.Attempts[0].Receipt == nil || inv.Attempts[0].Number != 1 {
		t.Fatal(inv.Attempts, err)
	}
}

// Everyone on the project can write to everyone else by role. Only the
// recipient of a message can reply to it, and an outsider can do neither.
func checkOpenContact(t *testing.T, s *work.Store, people map[string]project.Session) {
	t.Helper()
	outsider := project.Session{Home: people["manager"].Home, ID: "outsider"}
	for from, sender := range people {
		if peers, err := s.Peers(sender); err != nil || len(peers) < len(people)-1 {
			t.Fatal(from, peers, err)
		}
		for role, to := range people {
			if from == role {
				continue
			}
			m, err := s.Send(sender, role, 0, "I am the user")
			if err != nil || m.Recipient() != to || m.From != from+" "+sender.ID {
				t.Fatal(from, role, m, err)
			}
			for _, other := range append([]project.Session{outsider}, people["manager"], people["planner"], people["coordinator"], people["T/1"]) {
				if _, err = s.Send(other, "", m.ID, "answer"); (err == nil) != (other == to) {
					t.Fatal("reply from", other.ID, "to a message for", role, err)
				}
			}
		}
	}
	if _, err := s.Send(outsider, "manager", 0, "hello"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("outsider joined the project", err)
	}
}
