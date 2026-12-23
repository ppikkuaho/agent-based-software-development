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

const pickupUsage = `gui2 pickup ACTION WORKSPACE [--detach] (manager or coordinator, JSON on stdin)
  review    Job (functional-qa or code-review ID from review show)
  recheck   Decision (completed linked fix); returns to the original reviewer
Use gui2 prepared inspect for the current references. Each action picks up existing work,
not approval or a grant. With --detach the command returns a Dispatch directory; read
result.json and stderr.log there and inspect original work before retrying. A role's
return is not a handoff receipt. Use the same private paths as gui2 production begin.`

func pickup(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(pickupUsage)
		return nil
	}
	var mode string
	if len(args) == 3 && (args[2] == "--detach" || args[2] == "--dispatch-child") {
		mode = args[2]
	} else if len(args) != 2 {
		return errors.New(pickupUsage)
	}
	actor, err := sessions.Worker()
	if err != nil {
		actor, err = sessions.Current()
	}
	if err != nil {
		return err
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if actor != p.Manager {
		if err = s.CheckCoordinator(actor); err != nil {
			return err
		}
	}
	if mode == "--detach" {
		return dispatch(p, "pickup", args[0])
	}
	r, q, err := clients(p)
	if err != nil {
		return err
	}
	r.Home = actor.Home
	var result sessions.Outcome
	switch args[0] {
	case "review":
		var req struct{ Job string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		result, err = r.Review(req.Job, q.FetchPublished)
	case "recheck":
		var req struct{ Decision string }
		if err = dispatchInput(mode, &req); err != nil {
			return err
		}
		result, err = r.Recheck(s, req.Decision, q.FetchPublished)
	default:
		return errors.New(pickupUsage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
