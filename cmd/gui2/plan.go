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

const planUsage = `gui2 plan ACTION WORKSPACE [REVISION]
  record   from the attached planner, one JSON object on stdin:
           Job, Output, Release (as assigned), Previous (prior plan revision or empty),
           Suggested narrative: Sequence, Parallel, Verification, Alignment (design and architecture checks),
           Tickets (array of Ticket, Stage, Title, Description, Size, optional Also: other covered stages,
           and optional Requires: implementation ticket IDs).
           Shared (optional array of Stage, Ticket, Plan: link a local stage to a ticket in another current plan).
           A plan is not an executable order or approval.
  detail   from the attached planner: Ticket, Plans (all current covering plan revisions), Goal,
           Boundaries, Sources, Verification, optional Previous (order revision), Effort
           (low, medium, high, xhigh or max, if not the implementer's usual) and RequiresStages
           (Stage, Revision pairs for external functional prerequisites only; Revision is the design output).
  exhausted  from the attached planner: Reason (no more orders can be prepared yet)
  confirm  from the bound manager after rechecking the same output: Plan (current plan revision),
           Previous (prior planning release), Evidence and either or both of:
           Orders: all affected unaccepted ticket IDs mapped to detail revisions and started
           unfinished fixes mapped to correction decision revisions on that prior release.
           Prerequisites: unaffected stage names mapped to their accepted integrated versions
           on the original release. This confirms dependency use only, not a new acceptance.
  keep | withdraw  from the bound manager, about a started ticket whose design changed: Ticket, Reason.
           Kept, it goes on as ordered. Withdrawn, it frees its slot and will not land,
           and the plan has to do without it.
  orders   latest detail receipts, not proof of current eligibility
  show     list assignments, current plan receipts and any release impact
  read     retrieve the retained plan at a revision`

func plan(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(planUsage)
		return nil
	}
	if len(args) != 2 && !(len(args) == 3 && args[0] == "read") {
		return errors.New(planUsage)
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
	case "show", "orders":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		if args[0] == "orders" {
			return enc.Encode(inv.Details)
		}
		return enc.Encode(inv.PlannerAssignments)
	case "confirm":
		manager, err := sessions.Current()
		if err != nil {
			return err
		}
		var decision work.ImpactReview
		if err = input(&decision); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		ref, err := s.ConfirmImpact(manager, decision)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(struct{ Revision string }{ref})
	case "keep", "withdraw":
		manager, err := sessions.Current()
		if err != nil {
			return err
		}
		var d work.StartedDecision
		if err = input(&d); err != nil {
			return err
		}
		d.Decision = args[0]
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if err = s.DecideStarted(manager, d); err != nil {
			return err
		}
		execution.Continue(p)
		return nil
	case "record", "detail", "exhausted":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if args[0] == "exhausted" {
			var report struct{ Reason string }
			if err = input(&report); err != nil {
				return err
			}
			return s.Exhausted(actor, report.Reason)
		}
		if args[0] == "detail" {
			var d work.TicketDetail
			if err = input(&d); err != nil {
				return err
			}
			receipt, err := s.Detail(actor, d)
			if err != nil {
				return err
			}
			execution.Continue(p)
			return enc.Encode(receipt)
		}
		var draft work.ImplementationPlan
		if err = input(&draft); err != nil {
			return err
		}
		receipt, err := s.RecordPlan(actor, draft)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(receipt)
	default:
		return errors.New(planUsage)
	}
}
