package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const preparedUsage = `gui2 prepared ACTION WORKSPACE (one JSON object on stdin when indicated)
From the manager:
  pause      nothing new starts, lands or is told; running agents finish their turn
  resume     continue production, after a pause or when everything has stopped
From anyone:
  inspect    show outstanding attempts and recovery evidence; do not start or repair work
  stage      Stage, Revision (show ticket criteria and attempts and any recorded acceptance)
  policy     print the required landing.toml; do not install or activate anything
  reconcile  Ticket, Number (land a submission again whose landing could not be started or confirmed)
Production starts and lands tickets by itself. The coordinator returns what was not merged.
gui2 production --help begins it and sets how many implementers may work.
It uses gui2-freehand, dev and gui2-gate beside this executable. Before production begins, set FREEHAND_HOME,
GUI2_GO_SDK, GUI2_GO_MODULES, GUI2_AUTHORITY and GUI2_QUEUE_STATE to absolute paths. They are recorded once in
settings.json, beside the project's operations.`

func input(v any) error {
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

const coordinateUsage = `gui2 coordinate correct WORKSPACE (attached coordinator)
Return an observed landing failure to its original implementer, as the next
attempt of the same ticket. JSON on stdin: Ticket, Number, Cause. GUI 2 tells the
implementer, also when every slot is taken. A landed ticket is complete by itself.`

func delivery(scope string, args []string) error {
	usage := preparedUsage
	if scope == "coordinate" {
		usage = coordinateUsage
	}
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if len(args) != 2 || (scope == "coordinate" && args[0] != "correct") {
		return errors.New(usage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	if scope == "coordinate" {
		return correct(p)
	}
	out := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "stage":
		var req struct{ Stage, Revision string }
		if err = input(&req); err != nil {
			return err
		}
		view, err := work.Stage(p, req.Stage, req.Revision)
		if err != nil {
			return err
		}
		return out.Encode(view)
	case "inspect":
		state, err := execution.Inspect(p)
		if err != nil {
			return err
		}
		return out.Encode(state)
	case "policy":
		_, q, err := clients(p)
		if err != nil {
			return err
		}
		fmt.Print(q.Policy())
		return nil
	case "pause", "resume", "reconcile":
	default:
		return errors.New(usage)
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if args[0] == "reconcile" {
		_, q, err := clients(p)
		if err != nil {
			return err
		}
		var a work.Attempt
		if err = input(&a); err != nil {
			return err
		}
		o, err := q.Deliver(s, a)
		if err != nil {
			return err
		}
		return out.Encode(o)
	}
	actor, err := managing(p)
	if err != nil {
		return err
	}
	if args[0] == "pause" {
		return s.Pause(actor, true)
	}
	return execution.Resume(p, s, actor)
}

// managing is the calling conversation if it is the project's manager.
func managing(p project.Project) (project.Session, error) {
	actor, err := sessions.Current()
	if err == nil && actor != p.Manager {
		err = fmt.Errorf("%w: only the project's manager does this", work.ErrAuthority)
	}
	return actor, err
}

func correct(p project.Project) error {
	actor, err := sessions.Worker()
	if err != nil {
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
	var req struct {
		work.Attempt
		Cause string
	}
	if err = input(&req); err != nil {
		return err
	}
	next, err := s.Correct(actor, req.Attempt, req.Cause)
	if err != nil {
		return err
	}
	_, err = execution.Return(p, s, next.Attempt, next.Session)
	execution.Continue(p)
	return errors.Join(err, json.NewEncoder(os.Stdout).Encode(next.Attempt))
}

func clients(p project.Project) (execution.Runner, integration.Queue, error) {
	var r execution.Runner
	var q integration.Queue
	bin, err := os.Executable()
	if err != nil {
		return r, q, err
	}
	dir, err := p.Operations()
	if err != nil {
		return r, q, err
	}
	set, err := execution.ReadSettings(p)
	if errors.Is(err, os.ErrNotExist) {
		set, err = execution.Settings{Home: os.Getenv("FREEHAND_HOME"),
			SDK: os.Getenv("GUI2_GO_SDK"), Modules: os.Getenv("GUI2_GO_MODULES"),
			Authority: os.Getenv("GUI2_AUTHORITY"), QueueState: os.Getenv("GUI2_QUEUE_STATE"), Path: os.Getenv("PATH")}, nil
	}
	if err != nil {
		return r, q, err
	}
	r = execution.Runner{Project: p, Bin: filepath.Dir(bin), Settings: set}
	q = integration.Queue{Checkout: p.Workspace, Authority: r.Authority, State: r.QueueState,
		Gate: filepath.Join(r.Bin, "gui2-gate"), Checks: development.GoCheck{SDK: r.SDK, Modules: r.Modules, Runs: filepath.Join(dir, "runs")}}
	for _, v := range []string{q.Authority, q.State, r.SDK, r.Modules} {
		if !filepath.IsAbs(v) {
			return r, q, errors.New("absolute private queue and check paths required; see gui2 prepared --help")
		}
	}
	return r, q, nil
}
