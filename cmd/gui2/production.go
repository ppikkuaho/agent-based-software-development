package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const productionUsage = `gui2 production ACTION WORKSPACE (bound manager only)
  assignment   retain an architecture or operational assignment from stdin as text; no start
  begin        after verification and user authorization, JSON: AssignmentRevision,
               VerificationRef, AuthorizationRef, ArchitectEffort, CoordinatorEffort
               Returns the recorded entry and detached dispatch, not proof of launch.
               Inspect original jobs before retry. Requires the private delivery paths.
  allowance    separate initial grant: AuthorizationRef, Decision and Slots (JSON)
Use gui2 prepared inspect for the entry, actual launches and outstanding work.`

func production(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(productionUsage)
		return nil
	}
	child := len(args) == 3 && args[0] == "begin" && args[2] == "--dispatch-child"
	if len(args) != 2 && !child {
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
		if child {
			var launch execution.InitialJobs
			if err = input(&launch); err != nil {
				return err
			}
			if err = acknowledgeDispatch(); err != nil {
				return err
			}
			if err = r.StartInitialJobs(launch); err != nil {
				return err
			}
			return out.Encode(launch.Entry)
		}
		var req struct {
			work.Production
			execution.InitialEffort
		}
		if err = input(&req); err != nil {
			return err
		}
		if strings.TrimSpace(req.ArchitectEffort) == "" || strings.TrimSpace(req.CoordinatorEffort) == "" {
			return errors.New("both role efforts required")
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		entry, err := s.Begin(actor, req.Production)
		if err != nil {
			return err
		}
		if err = r.Record(p); err != nil {
			return err
		}
		data, err := json.Marshal(execution.InitialJobs{Entry: entry, InitialEffort: req.InitialEffort})
		if err != nil {
			return err
		}
		dir, err := handoff(p, "production", "begin", bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("entry recorded; inspect original jobs: %w", err)
		}
		return out.Encode(struct {
			work.Entry
			Dispatch string
		}{entry, dir})
	default:
		return errors.New(productionUsage)
	}
}
