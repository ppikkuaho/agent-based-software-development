package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/work"
)

const productionUsage = `gui2 production ACTION WORKSPACE (bound manager only)
  assignment   retain an architecture or operational assignment from stdin as text; no start
  begin        after verification and user authorization, JSON: AssignmentRevision,
               VerificationRef, AuthorizationRef
               Records the entry and the private delivery paths. The architect and the
               coordinator then start by themselves, and what follows is told to whoever decides.
  change       record that another retained assignment is in force from now on, JSON:
               AssignmentRevision, Previous (the one in force, see prepared inspect), Decision
               (the words it rests on, and where they are recorded; a reviewer may see nothing else
               of it). It can go back to an earlier text, with a decision of its own.
               Reviews that start later judge against it. It starts, stops and releases nothing
               and tells nobody: write to the architect if the architecture has to follow, and
               release a design again if it still fits.
  allowance    how many implementers may work at once, now or changed later, JSON: Slots, and
               Decision (what the number rests on). Until it is set, no ticket starts.
Use gui2 prepared inspect for the entry, the assignment in force, actual launches and outstanding work.`

func production(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(productionUsage)
		return nil
	}
	if len(args) != 2 {
		return errors.New(productionUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	actor, err := managing(p)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "assignment":
		text, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		ref, err := p.Retain(string(text))
		if err != nil {
			return err
		}
		return out.Encode(struct{ AssignmentRevision string }{ref})
	case "change":
		var req struct{ AssignmentRevision, Previous, Decision string }
		if err = input(&req); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		change, err := s.ChangeAssignment(actor, work.AssignmentChange{AssignmentRevision: req.AssignmentRevision, Previous: req.Previous, Decision: req.Decision})
		if err != nil {
			return err
		}
		return out.Encode(change)
	case "allowance":
		var req struct {
			Decision         string
			Slots            *int
			AuthorizationRef string // begin has it. Repeating it here says nothing more.
		}
		if err = input(&req); err != nil {
			return err
		}
		if req.Slots == nil {
			return errors.New("Slots required: how many implementers may work at once")
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		err = s.SetAllowance(actor, req.Decision, *req.Slots)
		if err == nil {
			execution.Continue(p)
		}
		return err
	case "begin":
		r, _, err := clients(p)
		if err != nil {
			return err
		}
		r.Home = actor.Home
		var req work.Production
		if err = input(&req); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		entry, err := s.Begin(actor, req)
		if err != nil {
			return err
		}
		if err = r.Record(p); err != nil {
			return err
		}
		execution.Continue(p)
		return out.Encode(entry)
	default:
		return errors.New(productionUsage)
	}
}
