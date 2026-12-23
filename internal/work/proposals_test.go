package work_test

import (
	"errors"
	"path/filepath"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestProposalPairUsesOneArchitectureJob(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	actor := project.Session{Home: home, ID: "architect"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "workspace"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("project assignment")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	parent := entry.ArchitectureJob
	r, err := s.ReserveInitial(entry, parent, t.TempDir())
	must(err)
	must(s.AttachInitial(r, actor))
	common := work.ProposalInputs{Brief: "compare interfaces", Inputs: "reader and editor responsibilities"}
	if _, err = s.PrepareProposals(manager, parent, "notes", common); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	pair, err := s.PrepareProposals(actor, parent, "notes", common)
	must(err)
	again, err := s.PrepareProposals(actor, parent, "notes", common)
	must(err)
	if again != pair || pair.First == pair.Second {
		t.Fatal(pair, again)
	}
	changed := common
	changed.Inputs += " with different requirements"
	if _, err = s.PrepareProposals(actor, parent, "notes", changed); !errors.Is(err, work.ErrChanged) {
		t.Fatal(err)
	}
	if _, err = s.Proposal(manager, parent, pair.Key, pair.First); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	if _, err = s.Proposal(actor, parent, pair.Key, entry.CoordinatorJob); !errors.Is(err, work.ErrAttempt) {
		t.Fatal(err)
	}
	first, err := s.Proposal(actor, parent, pair.Key, pair.First)
	must(err)
	second, err := s.Proposal(actor, parent, pair.Key, pair.Second)
	must(err)
	if first.Inputs() != common || second.Inputs() != common {
		t.Fatal("unequal comparison material")
	}
	_, err = s.ReserveProposal(first, t.TempDir())
	must(err)
	if _, err = s.ReserveProposal(first, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal(err)
	}
	must(s.Pause(manager, true))
	if _, err = s.ReserveProposal(second, t.TempDir()); !errors.Is(err, work.ErrPaused) {
		t.Fatal(err)
	}
	must(s.Pause(manager, false))
	r, err = s.ReserveProposal(second, t.TempDir())
	must(err)
	if err = s.AttachInitial(r, actor); err == nil {
		t.Fatal("delegate reused its parent session")
	}
	delegate := project.Session{Home: home, ID: "delegate"}
	must(s.AttachInitial(r, delegate))
	if _, err = s.Send(actor, pair.First, 0, "check"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("sent to unconfirmed launch", err)
	}
	// The same words sent twice are two messages.
	question, err := s.Send(actor, pair.Second, 0, "check")
	must(err)
	repeated, err := s.Send(actor, delegate.ID, 0, "check")
	must(err)
	if question.Recipient() != delegate || repeated.Recipient() != delegate || question.ID == repeated.ID {
		t.Fatal(question, repeated)
	}
	// A session of the same name in another home is another session.
	wrong := project.Session{Home: t.TempDir(), ID: delegate.ID}
	if _, err = s.Send(wrong, "", question.ID, "answer"); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("answered for another session", err)
	}
	must(s.Accept(wrong, []int64{question.ID}))
	if held, err := s.Pending(delegate); err != nil || len(held) != 2 {
		t.Fatal(held, err)
	}
	answer, err := s.Send(delegate, "", question.ID, "agreed")
	must(err)
	if answer.Recipient() != actor || answer.ReplyTo != question.ID {
		t.Fatal(answer)
	}
	// Following up on a single call must not create another pair or
	// silently transfer it to a different delegate.
	target, err := s.ProposalTarget(second, "update")
	must(err)
	if target.Session != delegate {
		t.Fatal(target)
	}
	if _, err = s.TakeProposalTurn(first, target, t.TempDir()); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("wrong delegate", err)
	}
	follow, err := s.TakeProposalTurn(second, target, t.TempDir())
	must(err)
	if _, err = s.ProposalTarget(second, "update"); !errors.Is(err, work.ErrReserved) {
		t.Fatal("duplicate", err)
	}
	must(s.AttachInitial(follow, delegate))
	calls, err := work.ProposalLaunches(p, pair.Key)
	must(err)
	if calls[0].FollowUp != nil || calls[1].FollowUp == nil || calls[1].FollowUp.Confirmed == "" {
		t.Fatal(calls)
	}
	v, err := work.Inspect(p)
	must(err)
	if len(v.Proposals) != 1 || v.Proposals[0] != pair || v.Entry == nil || *v.Entry != entry || v.Authorized {
		t.Fatal(v)
	}
	if len(v.Launches) != 3 || v.Launches[1].Session != nil || v.Launches[2].Session == nil || v.Launches[2].Session.ID != "delegate" {
		t.Fatal(v)
	}
}
