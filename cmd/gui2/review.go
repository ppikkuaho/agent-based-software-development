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
  show    independent jobs, reservations and report receipts. The QA of small stages names the others
          it covers in Also, and in ToCome those it still waits for
  request bound manager only: Key, Stage, Revision (design output), IntegratedVersion
          (any commit of main, also one with nothing of the stage), Assignment. Additional code review of
          a stage of which a ticket has started; not an acceptance. The review starts by itself.
  read    retrieve a retained report or decision by revision
  decisions  list finding decisions and their original report references
  decide  attached coordinator or bound manager, about any finding, also during a pause:
          Report (revision), Number (one-based finding), Previous (latest decision or empty),
          Disposition (investigate, defer, dismiss, refer, correct, close), Reason,
          ClosingCondition (required for correct, no effect otherwise). Only the coordinator refers.
          If somebody else decided meanwhile, it is refused and names the latest decision.
          A new decision does not stop a correction that has started, and its reviewer is not asked to check it;
          gui2 plan withdraw stops it. A correction that has not started does not start any more.
  fix     attached coordinator, also during a pause: Decision (correction revision), new Ticket, Title, Goal,
          Boundaries, Sources, Verification and optional Size, Effort, Model (one that Models in the project's
          settings.json lists as {"Model": NAME}; a second implementer gets the usual one) and Files (array of
          paths from the root of the repository: the implementer has these files in full from its first call, as they are when it starts).
          Uses the original finding and closing condition.
          Also (optional): array of the numbers of further findings of the same report that this order corrects too.
          The order gets their text, and each is closed at once with a reason that names this one. There is one
          recheck, against the closing condition of the decision: write it so that it covers them too.
          The first stays open until then. If the correction is withdrawn, replaced or does not meet the
          condition, only the first comes back; Also in its order names the others.
          Refused if a correction of one of them is already under way.
  checkout  original reviewer: Decision. Return the order and separate published fix checkout.
  recheck   original reviewer: Decision, IntegratedVersion, Result (met or unresolved),
            ConditionEvidence, AffectedBehavior. Check the returned checkout, not the original.
  record  attached reviewer only, one JSON object on stdin:
          Job, Kind, Accepted, Stage, Revision and IntegratedVersion from the assigned job;
          Evidence or Findings (each with Condition, Evidence and Consequence).
          FromTicket in a finding: the ticket of the stage that the fault came from. Leave it out if you cannot say.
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
		r, err := client(p)
		if err != nil {
			return err
		}
		mainline, err := r.Main.MainlineAt(req.IntegratedVersion)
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
			r, err := client(p)
			if err != nil {
				return err
			}
			checkout, err := r.RecheckInput(s, actor, req.Decision)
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
