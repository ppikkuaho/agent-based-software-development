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
  recover-wait Ticket, Number, Key, Effort (after investigation of an interrupted wait)
  inbox      list open agent questions for assisted routing
  reply      Ticket, Number, Key, Answer (record the actual manager relay)
  pause | resume
  correct    Ticket, Number, Cause, Effort (returns the failure to its original implementer)
  accept     Stage, Revision, IntegratedVersion, Criteria, Evidence, Assessor (assisted judgment)
  complete   Ticket, Number, Evidence (verification of the landed ticket, not stage acceptance)
  For correct and recover-wait, append --detach after WORKSPACE to keep the manager
  available for follow-up questions. Dispatch confirms command handoff only, not a
  worker start. Read result.json and stderr.log there; inspect before any retry.
For private local operation:
  stage      Stage, Revision (show reviewed ticket criteria and attempts and any recorded acceptance)
  inspect    show outstanding attempts and recovery evidence; do not start or repair work
  policy     print the required landing.toml; do not install or activate anything
  deliver    Ticket, Revision, Effort (check outstanding work, then one prepared order and checked integration)
  reconcile  Ticket, Number (recover an existing submission without starting another worker)
Delivery uses the private gui2-freehand, dev and gui2-gate beside this executable.
Set FREEHAND_HOME, GUI2_GO_SDK, GUI2_GO_MODULES, GUI2_AUTHORITY and GUI2_QUEUE_STATE to absolute paths.`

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

const coordinateUsage = `gui2 coordinate ACTION WORKSPACE (JSON on stdin from the attached coordinator)
  correct    Ticket, Number, Cause, Effort (observed failure on normal work only)
  complete   Ticket, Number, Evidence (verification of the landed ticket, not stage acceptance)
Append --detach to correct to return after handoff. Inspect the dispatch directory
and original operation before retrying. Same private delivery paths as gui2 prepared.`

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
	if scope == "coordinate" && action != "correct" && action != "complete" {
		return errors.New(usage)
	}
	var mode string
	if len(args) == 3 && (action == "correct" || action == "recover-wait") && (args[2] == "--detach" || args[2] == "--dispatch-child") {
		mode = args[2]
	} else if len(args) != 2 {
		return errors.New(usage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	var actor project.Session
	switch action {
	case "authorize", "release", "prepare", "pause", "resume", "complete", "correct", "inbox", "reply", "recover-wait", "accept":
		if scope == "coordinate" || scope == "contact" {
			actor, err = sessions.Worker()
			if err != nil && scope == "contact" {
				actor, err = sessions.Current()
			}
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
	if mode == "--detach" {
		return dispatch(p, scope, action)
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
	case "inbox":
		pending, e := s.Inbox(actor)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(pending)
	case "reply":
		var req struct {
			work.QuestionRef
			Answer string
		}
		if err = input(&req); err != nil {
			return err
		}
		return execution.Answer(p, s, actor, req.QuestionRef, req.Answer)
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
	}
	runner, q, err := clients(p)
	if err != nil {
		return err
	}
	var run execution.Run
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
		var req struct{ Ticket, Revision, Effort string }
		if err = input(&req); err != nil {
			return err
		}
		run, err = startDelivery(runner, q, s, req.Ticket, req.Revision, req.Effort)
	case "correct":
		var req struct {
			work.Attempt
			Cause, Effort string
		}
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		run, err = runner.Correct(actor, req.Attempt, req.Cause, req.Effort)
	case "recover-wait":
		var req struct {
			work.QuestionRef
			Effort string
		}
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		run, err = runner.RecoverWait(actor, req.QuestionRef, req.Effort)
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
	return finishDelivery(q, s, run, err)
}

func startDelivery(runner execution.Runner, q integration.Queue, s *work.Store, ticket, revision, effort string) (execution.Run, error) {
	plan, e := runner.Startup()
	if e != nil {
		return execution.Run{}, e
	}
	base, e := q.Base()
	if e != nil {
		return execution.Run{}, e
	}
	resumed := q.Pickup(s, plan.Submissions)
	if len(resumed) > 0 || len(plan.Investigate) > 0 {
		if e = json.NewEncoder(os.Stderr).Encode(struct {
			Recovered   []integration.Pickup
			Investigate []work.Attempt
		}{resumed, plan.Investigate}); e != nil {
			return execution.Run{}, e
		}
	}
	return runner.Start(ticket, revision, base, effort)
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
	r = execution.Runner{Project: p, Bin: filepath.Dir(bin), Home: os.Getenv("FREEHAND_HOME"),
		SDK: os.Getenv("GUI2_GO_SDK"), Modules: os.Getenv("GUI2_GO_MODULES"),
		Authority: os.Getenv("GUI2_AUTHORITY"), QueueState: os.Getenv("GUI2_QUEUE_STATE")}
	q = integration.Queue{Checkout: p.Workspace, Authority: r.Authority, State: r.QueueState,
		Gate: filepath.Join(r.Bin, "gui2-gate"), Checks: development.GoCheck{SDK: r.SDK, Modules: r.Modules, Runs: filepath.Join(dir, "runs")}}
	for _, v := range []string{q.Authority, q.State, r.SDK, r.Modules} {
		if !filepath.IsAbs(v) {
			return r, q, errors.New("absolute private queue and check paths required; see gui2 prepared --help")
		}
	}
	return r, q, nil
}
