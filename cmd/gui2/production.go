package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const productionUsage = `gui2 production ACTION WORKSPACE (bound manager only)
  assignment   retain an architecture or operational assignment from stdin as text; no start
  begin        after verification and user authorization, JSON: AssignmentRevision,
               VerificationRef, AuthorizationRef
               Records the entry and the private delivery paths. The architect and the
               coordinator then start by themselves, and what follows is told to whoever decides.
  allowance    how many implementers may work at once, also to change it later: AuthorizationRef, Decision and Slots (JSON)
Use gui2 prepared inspect for the entry, actual launches and outstanding work.`

func production(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(productionUsage)
		return nil
	}
	if len(args) != 2 {
		return errors.New(productionUsage)
	}
	actor, err := sessions.Current()
	if err != nil {
		return err
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	if p.Manager != actor {
		return work.ErrAuthority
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
	case "allowance":
		var req struct {
			AuthorizationRef, Decision string
			Slots                      *int
		}
		if err = input(&req); err != nil {
			return err
		}
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		if inv.Entry == nil || req.AuthorizationRef != inv.Entry.AuthorizationRef || req.Slots == nil {
			return work.ErrAuthority
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		err = s.SetAllowance(actor, *inv.Entry, req.Decision, *req.Slots)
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
