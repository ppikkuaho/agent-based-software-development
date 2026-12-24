package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const reviewUsage = `gui2 review ACTION WORKSPACE [REVISION]
  show    independent jobs, reservations and report receipts
  request bound manager only: Key, Stage, Revision (design output), IntegratedVersion
          (any commit of main, also one with nothing of the stage), Assignment. Additional code review of
          a stage of which a ticket has started; not an acceptance. The review starts by itself.
  read    retrieve a retained report or decision by revision
  decisions  list finding decisions and their original report references
  decide  attached coordinator; for referred matters, the bound interactive manager:
          Report (revision), Number (one-based finding), Previous (prior decision or empty),
          Disposition (investigate, defer, dismiss, refer, correct, close), Reason,
          ClosingCondition (required for correct only)
  fix     attached coordinator: Decision (correction revision), new Ticket, Title, Goal,
          Boundaries, Sources, Verification and optional Size and Effort. Uses the original finding and closing condition.
  checkout  original reviewer: Decision. Return the order and separate published fix checkout.
  recheck   original reviewer: Decision, IntegratedVersion, Result (met or unresolved),
            ConditionEvidence, AffectedBehavior. Check the returned checkout, not the original.
  record  attached reviewer only, one JSON object on stdin:
          Job, Kind, Accepted, Stage, Revision and IntegratedVersion from the assigned job;
          Evidence or Findings (each with Condition, Evidence and Consequence).
          Suggested: Examined, Checks, Gaps, Conclusion and, for code findings, ProposedChange.`

func review(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(reviewUsage)
		return nil
	}
	if len(args) != 2 && !(len(args) == 3 && args[0] == "read") {
		return errors.New(reviewUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	if len(args) == 3 {
		return printRevision(p, args[2])
	}
	enc := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "request":
		manager, err := sessions.Current()
		if err != nil {
			return err
		}
		if manager != p.Manager {
			return work.ErrAuthority
		}
		var req work.CodeRequest
		if err = input(&req); err != nil {
			return err
		}
		_, main, err := clients(p)
		if err != nil {
			return err
		}
		mainline, err := main.MainlineAt(req.IntegratedVersion)
		if err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		job, err := s.RequestCode(manager, req, mainline)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(job)
	case "show", "decisions":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		if args[0] == "decisions" {
			return enc.Encode(inv.FindingDecisions)
		}
		return enc.Encode(inv.Reviews)
	case "decide", "fix", "record", "checkout", "recheck":
		actor, err := sessions.Worker()
		if err != nil && args[0] == "decide" {
			actor, err = sessions.Current()
		}
		if err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		switch args[0] {
		case "checkout":
			var req struct{ Decision string }
			if err = input(&req); err != nil {
				return err
			}
			runner, main, err := clients(p)
			if err != nil {
				return err
			}
			checkout, err := runner.RecheckInput(s, actor, req.Decision, main)
			if err != nil {
				return err
			}
			return enc.Encode(checkout)
		case "recheck":
			err = reviewAction(enc, actor, s.RecordRecheck)
		case "decide":
			err = reviewAction(enc, actor, s.DecideFinding)
		case "fix":
			err = reviewAction(enc, actor, s.IssueFix)
		default:
			err = reviewAction(enc, actor, s.RecordReview)
		}
		if err == nil {
			execution.Continue(p)
		}
		return err
	default:
		return errors.New(reviewUsage)
	}
}

func reviewAction[T, R any](enc *json.Encoder, actor project.Session, run func(project.Session, T) (R, error)) error {
	var request T
	if err := input(&request); err != nil {
		return err
	}
	result, err := run(actor, request)
	if err != nil {
		return err
	}
	return enc.Encode(result)
}
