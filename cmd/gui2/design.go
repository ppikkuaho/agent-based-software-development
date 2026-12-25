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

const designUsage = `gui2 design ACTION WORKSPACE [OUTPUT]
  offer   from the attached designer, one JSON object on stdin:
          Review (assigned release reference), Design, Trace, Planning (assignment text),
          Stages (array of Stage, Criteria, optional Requires: names of other stages of this design that it needs, and optional Small: true).
          The small stages of a design get one QA together, once the last of them is accepted.
          Returns a retained output and held planning job, not acceptance or a planner start.
          Until the manager has decided about it, another offer with the same Review replaces it.
          After a return, offer again with the same Review, also if the text is unchanged.
  history list prior returned outputs and their linked replacement references
  review  from the bound manager, one JSON object on stdin:
          Revision (functional output), Assignment (planning job), Previous (prior planning review or empty),
          Decision (release, hold, return), Reason, Evidence (comparison with the original requirements and sources).
          You can take a return back until the designer has been told of it. After that it needs a new offer.
          This reviews a proposal to plan, not the resulting plan or stage acceptance.
  show    list planning handoffs and recorded reviews; NeedsImpactReview overrides an old release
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
	case "show", "history":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		if args[0] == "history" {
			return enc.Encode(inv.DesignRevisions)
		}
		return enc.Encode(append(inv.HeldPlanning, inv.ReleasedPlanning...))
	case "review":
		actor, err := sessions.Current()
		if err != nil {
			return err
		}
		var c work.Comparison
		if err = input(&c); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		review, err := s.ReviewPlanning(actor, c)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(review)
	case "offer":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		var d work.FunctionalDesign
		if err = input(&d); err != nil {
			return err
		}
		receipt, err := s.OfferFunctional(actor, d)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(receipt)
	default:
		return errors.New(designUsage)
	}
}
