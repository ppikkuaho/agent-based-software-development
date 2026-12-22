package work_test

import (
	"encoding/json"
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
	address := func(to project.Session) (json.RawMessage, error) { return json.Marshal(to.ID) }
	if _, err = s.Send(actor, "check", work.Address{Job: pair.First}, address); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("sent to unconfirmed launch", err)
	}
	to := work.Address{Job: pair.Second}
	id, err := s.Send(actor, "check", to, address)
	must(err)
	replay, err := s.Send(actor, "check", to, address)
	must(err)
	if id != replay {
		t.Fatal("duplicate consultation")
	}
	if _, err = s.Send(actor, "check", work.Address{Job: "manager"}, address); !errors.Is(err, work.ErrChanged) {
		t.Fatal("retargeted message", err)
	}
	inbox, err := s.Contacts(delegate, false)
	must(err)
	if len(inbox) != 1 || inbox[0].ID != id || string(inbox[0].Message) != `"delegate"` {
		t.Fatal(inbox)
	}
	for _, wrong := range []project.Session{manager, actor, {Home: t.TempDir(), ID: delegate.ID}} {
		if err = s.AnswerContact(wrong, id, address); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("answered for another role", err)
		}
	}
	must(s.AnswerContact(delegate, id, address))
	must(s.AnswerContact(delegate, id, address))
	sent, err := s.Contacts(actor, true)
	must(err)
	if len(sent) != 1 || string(sent[0].Answer) != `"architect"` || sent[0].Answered == "" {
		t.Fatal(sent)
	}
	if inbox, err = s.Contacts(delegate, false); err != nil || len(inbox) != 0 {
		t.Fatal(inbox, err)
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
