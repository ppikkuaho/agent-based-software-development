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

const assessUsage = `gui2 assess WORKSPACE
  Attached production coordinator only. Supply Stage, Revision (functional output),
  IntegratedVersion (full mainline commit) and Evidence as JSON on stdin.
  Records a judgment against the reviewed criteria after checking the published work.
  Neither the review work itself nor implementation permission is part of this action.`

func assess(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(assessUsage)
		return nil
	}
	if len(args) != 1 {
		return errors.New(assessUsage)
	}
	actor, err := sessions.Worker()
	if err != nil {
		return err
	}
	p, err := project.Open(args[0])
	if err != nil {
		return err
	}
	var a work.StageAssessment
	if err = input(&a); err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if err = s.CheckCoordinator(actor); err != nil {
		return err
	}
	view, err := work.Stage(p, a.Stage, a.Revision)
	if err != nil {
		return err
	}
	_, main, err := clients(p)
	if err != nil {
		return err
	}
	covered, err := main.Coverage(view, a.IntegratedVersion)
	if err != nil {
		return err
	}
	receipt, err := s.Assess(actor, a, covered)
	if err != nil {
		return err
	}
	execution.Continue(p)
	return json.NewEncoder(os.Stdout).Encode(receipt)
}
