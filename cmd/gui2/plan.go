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

const planUsage = `gui2 plan ACTION WORKSPACE [REVISION]
  record   from the attached planner, one JSON object on stdin:
           Job, Output, Release (as assigned), Previous (prior plan revision or empty),
           Sequence, Parallel, Verification, Alignment (checks against design and architecture),
           Tickets (array of Ticket, Stage, Title, Description, Size, optional Also: other covered stages,
           and optional Requires: implementation ticket IDs).
           Shared (optional array of Stage, Ticket, Plan: link a local stage to a ticket in another current plan).
           A plan is not an executable order or approval.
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
	case "show":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		return enc.Encode(inv.PlannerAssignments)
	case "record":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		var draft work.ImplementationPlan
		if err = input(&draft); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		receipt, err := s.RecordPlan(actor, draft)
		if err != nil {
			return err
		}
		return enc.Encode(receipt)
	default:
		return errors.New(planUsage)
	}
}
