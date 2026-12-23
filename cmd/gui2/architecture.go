package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const architectureUsage = `gui2 architecture ACTION WORKSPACE [REVISION | KEY | --detach]
  delegate  attached architect: Job, Key, Brief, Inputs, Effort on stdin. Two independent proposals
            on the same assignment. Append --detach after WORKSPACE to return after handoff.
  follow    attached architect: Job (parent), Key (comparison), Call (delegate job),
            Request (new request key), Assignment and Effort. Returns both latest results.
  results   append the comparison Key after WORKSPACE for both calls, replies and output paths.
  offer   from the attached architect; one JSON object on stdin:
          Job, Previous (prior output revision or empty), Architecture, Trace, Rationale,
          Assignments (array of ID and Basis, the complete assignment including applicable interfaces).
          Supply actual texts, not paths. Returns the retained offer references; not a release.
  review  from the bound manager; one JSON object on stdin:
          Revision, Assignment, Previous (prior review reference or empty), Decision (release, hold, return),
          Reason, Evidence (comparison with the original requirements, trace and rationale).
          Returns the recorded decision. Replays return the original receipt, not current eligibility.
  show    current or specified architecture revision, review references and current impacts
  read    exact retained text for the specified revision, assignment basis, trace, rationale or review reference`

func architecture(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(architectureUsage)
		return nil
	}
	if len(args) < 2 || len(args) > 3 {
		return errors.New(architectureUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	if args[0] == "delegate" {
		return delegate(p, args[2:])
	}
	if len(args) == 3 {
		switch args[0] {
		case "results":
			return showProposals(p, args[2])
		case "read":
			return printRevision(p, args[2])
		case "show":
			view, err := work.ReadArchitecture(p, args[2])
			if err != nil {
				return err
			}
			return enc.Encode(view)
		default:
			return errors.New(architectureUsage)
		}
	}
	var actor project.Session
	switch args[0] {
	case "show":
		state, err := work.Inspect(p)
		if err != nil {
			return err
		}
		return enc.Encode(state.Architecture)
	case "offer", "follow":
		actor, err = sessions.Worker()
	case "review":
		actor, err = sessions.Current()
	default:
		return errors.New(architectureUsage)
	}
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if args[0] == "follow" {
		var req struct{ Job, Key, Call, Request, Assignment, Effort string }
		if err = input(&req); err != nil {
			return err
		}
		call, err := s.Proposal(actor, req.Job, req.Key, req.Call)
		if err != nil {
			return err
		}
		bin, err := os.Executable()
		if err != nil {
			return err
		}
		r := execution.Runner{Project: p, Bin: filepath.Dir(bin), Settings: execution.Settings{Home: actor.Home}}
		_, err = r.FollowProposal(s, actor, call, req.Request, req.Assignment, req.Effort)
		return errors.Join(err, showProposals(p, req.Key))
	}
	if args[0] == "offer" {
		var d work.ArchitectureDraft
		if err = input(&d); err != nil {
			return err
		}
		o, err := s.OfferDraft(actor, d)
		if err != nil {
			return err
		}
		return enc.Encode(o)
	}
	var comparison work.Comparison
	if err = input(&comparison); err != nil {
		return err
	}
	r, err := s.ReviewComparison(actor, comparison)
	if err != nil {
		return err
	}
	return enc.Encode(r)
}

func delegate(p project.Project, mode []string) error {
	actor, err := sessions.Worker()
	if err != nil {
		return err
	}
	if len(mode) != 0 {
		switch mode[0] {
		case "--detach":
			return dispatch(p, "architecture", "delegate")
		case "--dispatch-child":
		default:
			return errors.New(architectureUsage)
		}
	}
	var req struct {
		Job, Key, Effort string
		work.ProposalInputs
	}
	if err = input(&req); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	pair, err := s.PrepareProposals(actor, req.Job, req.Key, req.ProposalInputs)
	if err != nil {
		return err
	}
	if len(mode) != 0 {
		if err = acknowledgeDispatch(); err != nil {
			return err
		}
	}
	r := execution.Runner{Project: p, Bin: filepath.Dir(bin), Settings: execution.Settings{Home: actor.Home}}
	err = r.Delegate(actor, pair, req.Effort)
	return errors.Join(err, showProposals(p, req.Key))
}

func showProposals(p project.Project, key string) error {
	calls, err := execution.ProposalResults(p, key)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(calls)
}
