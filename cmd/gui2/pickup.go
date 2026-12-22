package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const pickupUsage = `gui2 pickup ACTION WORKSPACE [--detach] (manager or coordinator, JSON on stdin)
  coordinate  bound manager only: Key, AssignmentRevision (retained operational assignment), Effort
              Reuse Key only for the same request. The text may recur. No new allowance.
  architecture  Decision (returned architecture assignment), Effort; original architect
  design    Release (architecture review Ref), Effort
  revise    Decision (manager return reference), Effort; claims for the original designer
  plan      Release (planning review Ref), Effort; uses the project's original planner
  detail    Key, Plan, Amount, Reason, Effort; request further detail from that planner
  deliver   Ticket, Effort; current planned order or direct correction, through checked integration
  review    Job (accepted stage's functional-qa or code-review job ID), Effort
  recheck   Decision (completed linked fix), Effort; returns to the original reviewer
Use gui2 prepared inspect for the current references. Each action picks up existing work,
not approval or a grant. With --detach the command returns a Dispatch directory; read
result.json and stderr.log there and inspect original work before retrying. A role's
return is not a handoff receipt. Use the same private paths as gui2 production begin.`

func pickup(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(pickupUsage)
		return nil
	}
	var mode string
	if len(args) == 3 && (args[2] == "--detach" || args[2] == "--dispatch-child") {
		mode = args[2]
	} else if len(args) != 2 {
		return errors.New(pickupUsage)
	}
	actor, err := sessions.Worker()
	if err != nil {
		actor, err = sessions.Current()
	}
	if err != nil {
		return err
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if actor != p.Manager {
		if args[0] == "coordinate" {
			return work.ErrAuthority
		}
		if err = s.CheckCoordinator(actor); err != nil {
			return err
		}
	}
	if mode == "--detach" {
		return dispatch(p, "pickup", args[0])
	}
	r, q, err := clients(p)
	if err != nil {
		return err
	}
	r.Home = actor.Home
	var result sessions.Outcome
	switch args[0] {
	case "coordinate":
		var req struct{ Key, AssignmentRevision, Effort string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		result, err = r.Coordinate(s, actor, req.Key, req.AssignmentRevision, req.Effort)
	case "design", "plan":
		var req struct{ Release, Effort string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		if args[0] == "design" {
			result, err = r.Design(req.Release, req.Effort)
		} else {
			result, err = r.Plan(s, req.Release, req.Effort)
		}
	case "detail":
		var req struct {
			work.DetailNeed
			Effort string
		}
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		result, err = r.Detail(s, req.DetailNeed, req.Effort)
	case "review":
		var req struct{ Job, Effort string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		result, err = r.Review(req.Job, req.Effort, q.FetchPublished)
	case "recheck", "revise", "architecture":
		var req struct{ Decision, Effort string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		switch args[0] {
		case "architecture":
			result, err = r.ReturnArchitecture(s, req.Decision, req.Effort)
		case "revise":
			result, err = r.Revise(s, req.Decision, req.Effort)
		case "recheck":
			result, err = r.Recheck(s, req.Decision, req.Effort, q.FetchPublished)
		}
	case "deliver":
		var req struct{ Ticket, Effort string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		revision, err := s.ProductionOrder(req.Ticket)
		if err != nil {
			return err
		}
		run, err := startDelivery(r, q, s, req.Ticket, revision, req.Effort)
		return finishDelivery(q, s, run, err)
	default:
		return errors.New(pickupUsage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
