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

const reviewUsage = `gui2 review ACTION WORKSPACE [REVISION]
  show    independent jobs for normal stage acceptances, reservations and report receipts
  read    retrieve a retained report by revision
  record  attached reviewer only, one JSON object on stdin:
          Job, Kind, Accepted, Stage, Revision and IntegratedVersion from the assigned job;
          Examined, Checks, Evidence, Gaps, Conclusion and optional Findings
          (Condition, Evidence, Consequence and, for code review, ProposedChange).`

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
	case "show":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		return enc.Encode(inv.Reviews)
	case "record":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		var report work.ReviewReport
		if err = input(&report); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		receipt, err := s.RecordReview(actor, report)
		if err != nil {
			return err
		}
		return enc.Encode(receipt)
	default:
		return errors.New(reviewUsage)
	}
}
