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
From the bound manager during a locked turn:
  authorize  Decision, Slots (explicit separate prepared-delivery authority)
  release    Stage, Revision, Review, Previous (retained design and review references)
  prepare    Ticket, Stage, Revision, Title, Goal, Size, Boundaries, Sources, Acceptance, Verification, Requires, RequiresStages (Stage and Revision pairs)
             For a new fix on an accepted stage: PostAcceptance (Finding, Reviewer, ClosingCondition)
  pause      nothing new starts, lands or is told; running agents finish their turn
  resume     continue production, after a pause or when everything has stopped
  correct    Ticket, Number, Cause (returns the failure to its original implementer)
  accept     Stage, Revision, IntegratedVersion, Criteria, Evidence, Assessor (assisted judgment)
  complete   Ticket, Number, Evidence (verification of the landed ticket, not stage acceptance)
For private local operation:
  stage      Stage, Revision (show reviewed ticket criteria and attempts and any recorded acceptance)
  inspect    show outstanding attempts and recovery evidence; do not start or repair work
  policy     print the required landing.toml; do not install or activate anything
  deliver    Ticket, Revision (one prepared order, from its start to its checked landing)
  reconcile  Ticket, Number (land a prepared submission without starting another worker)
Ordinary production starts and lands tickets by itself. The coordinator returns what was not merged.
Delivery uses the private gui2-freehand, dev and gui2-gate beside this executable.
Set FREEHAND_HOME, GUI2_GO_SDK, GUI2_GO_MODULES, GUI2_AUTHORITY and GUI2_QUEUE_STATE to absolute paths.
production begin records them once in settings.json, beside the project's operations.`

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
	action := args[0]
	if len(args) != 2 || (scope == "coordinate" && action != "correct") {
		return errors.New(usage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	var actor project.Session
	switch action {
	case "authorize", "release", "prepare", "pause", "resume", "complete", "correct", "accept":
		if scope == "coordinate" {
			actor, err = sessions.Worker()
		} else {
			actor, err = sessions.Current()
			if err == nil && actor != p.Manager {
				return work.ErrAuthority
			}
		}
		if err != nil {
			return err
		}
	case "stage":
		var req struct{ Stage, Revision string }
		if err = input(&req); err != nil {
			return err
		}
		view, e := work.Stage(p, req.Stage, req.Revision)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(view)
	case "inspect":
		state, e := execution.Inspect(p)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(state)
	case "policy", "deliver", "reconcile":
	default:
		return errors.New(preparedUsage)
	}
	if action == "policy" {
		_, q, e := clients(p)
		if e != nil {
			return e
		}
		fmt.Print(q.Policy())
		return nil
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if scope == "coordinate" {
		if err = s.CheckCoordinator(actor); err != nil {
			return err
		}
	}
	switch action {
	case "authorize":
		var req struct {
			Decision string
			Slots    *int
		}
		if err = input(&req); err != nil {
			return err
		}
		if req.Slots == nil {
			return errors.New("explicit ordinary capacity required")
		}
		return s.AuthorizePrepared(actor, req.Decision, *req.Slots)
	case "release":
		var r work.Release
		if err = input(&r); err != nil {
			return err
		}
		return s.Release(actor, r)
	case "prepare":
		var o work.Order
		if err = input(&o); err != nil {
			return err
		}
		return s.Prepare(actor, o)
	case "pause":
		return s.Pause(actor, true)
	case "resume":
		return execution.Resume(p, s, actor)
	case "complete":
		var req struct {
			work.Attempt
			Evidence string
		}
		if err = input(&req); err != nil {
			return err
		}
		return s.Complete(actor, req.Attempt, req.Evidence)
	case "correct":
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
	runner, q, err := clients(p)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	switch action {
	case "accept":
		var a work.Assessment
		if err = input(&a); err != nil {
			return err
		}
		view, e := work.Stage(p, a.Stage, a.Revision)
		if e != nil {
			return e
		}
		covered, e := q.Coverage(view, a.IntegratedVersion)
		if e != nil {
			return e
		}
		return s.AcceptPrepared(actor, a, covered)
	case "deliver":
		var req struct{ Ticket, Revision string }
		if err = input(&req); err != nil {
			return err
		}
		run, err := runner.Start(req.Ticket, req.Revision, q.Base)
		return finishDelivery(q, s, run, err)
	case "reconcile":
		var a work.Attempt
		if err = input(&a); err != nil {
			return err
		}
		o, e := q.Deliver(s, a)
		if e != nil {
			return e
		}
		return out.Encode(o)
	}
	return errors.New(preparedUsage)
}

func finishDelivery(q integration.Queue, s *work.Store, run execution.Run, err error) error {
	out := json.NewEncoder(os.Stdout)
	if run.Receipt == nil {
		if run.Assignment.Ticket != "" {
			return errors.Join(err, out.Encode(run)) // Preserve the session and blocker for follow-up.
		}
		return err
	}
	// A missing sign-out is a separate follow-up, not a lost submission.
	observed, landingErr := q.Deliver(s, run.Receipt.Attempt)
	return errors.Join(err, landingErr, out.Encode(struct {
		Run     execution.Run
		Landing work.Observation
	}{run, observed}))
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
