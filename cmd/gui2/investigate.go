package main

import (
	"errors"
	"fmt"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const investigateUsage = `gui2 investigate WORKSPACE
Read Ticket, Number and Cause as JSON. Record the investigation of an observed
integration failure without starting a correction. Use the bound manager during
assisted delivery or the attached coordinator for a normal production ticket.`

func investigate(args []string) error {
	if len(args) == 1 && args[0] == "--help" {
		fmt.Println(investigateUsage)
		return nil
	}
	if len(args) != 1 {
		return errors.New(investigateUsage)
	}
	actor, err := sessions.Worker()
	if err != nil {
		if actor, err = sessions.Current(); err != nil {
			return err
		}
	}
	p, err := project.Open(args[0])
	if err != nil {
		return err
	}
	var req struct {
		work.Attempt
		Cause string
	}
	if err = input(&req); err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.RecordCause(actor, req.Attempt, req.Cause)
}
