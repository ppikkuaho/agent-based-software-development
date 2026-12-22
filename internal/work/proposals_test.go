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
	must(s.AttachInitial(r, project.Session{Home: home, ID: "delegate"}))
	v, err := work.Inspect(p)
	must(err)
	if len(v.Proposals) != 1 || v.Proposals[0] != pair || v.Entry == nil || *v.Entry != entry || v.Authorized {
		t.Fatal(v)
	}
	if len(v.Launches) != 3 || v.Launches[1].Session != nil || v.Launches[2].Session == nil || v.Launches[2].Session.ID != "delegate" {
		t.Fatal(v)
	}
}
