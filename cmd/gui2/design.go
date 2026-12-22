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

const designUsage = `gui2 design ACTION WORKSPACE [OUTPUT]
  offer   from the attached designer, one JSON object on stdin:
          Review (assigned release reference), Design, Trace, Planning (assignment text),
          Stages (array of Stage, Criteria and optional Requires: prerequisite stage names).
          Returns a retained output and held planning job, not acceptance or a planner start.
  show    list planning handoffs awaiting review, including affected work
  read    retrieve the exact retained JSON for an output reference`

func design(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(designUsage)
		return nil
	}
	if len(args) != 2 && !(len(args) == 3 && args[0] == "read") {
		return errors.New(designUsage)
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
		return enc.Encode(inv.HeldPlanning)
	case "offer":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		var d work.FunctionalDesign
		if err = input(&d); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		receipt, err := s.OfferFunctional(actor, d)
		if err != nil {
			return err
		}
		return enc.Encode(receipt)
	default:
		return errors.New(designUsage)
	}
}
