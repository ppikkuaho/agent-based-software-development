package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gui2/internal/execution"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const preparedUsage = `gui2 prepared ACTION WORKSPACE (one JSON object on stdin when indicated)
From the manager:
  pause      nothing new starts, is merged or is told; running agents finish their turn and
             take messages in it; a message for anyone else waits for the end of the pause
  resume     continue production, after a pause or when everything has stopped
From anyone:
  inspect    show outstanding attempts and recovery evidence; do not start or repair work
  stage      Stage, Revision (show ticket criteria and attempts and any recorded acceptance)
Production starts and merges tickets by itself.
gui2 production --help begins it and sets how many implementers may work.
It uses gui2-freehand and dev beside this executable. Before production begins, set FREEHAND_HOME
and GUI2_AUTHORITY to absolute paths; for Go checks on the pool's machines also GUI2_GO_SDK, the
archive of Go for Linux, and GUI2_GO_MODULES, that of the project's modules, always both. They are
recorded once in settings.json, beside the project's operations.`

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

func prepared(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(preparedUsage)
		return nil
	}
	if len(args) != 2 {
		return errors.New(preparedUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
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
	case "pause", "resume":
	default:
		return errors.New(preparedUsage)
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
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

func clients(p project.Project) (execution.Runner, merging.Merger, error) {
	var r execution.Runner
	var m merging.Merger
	own, err := sessions.OwnFolder()
	if err != nil {
		return r, m, err
	}
	set, err := execution.ReadSettings(p)
	if errors.Is(err, os.ErrNotExist) {
		set, err = execution.Settings{Home: os.Getenv("FREEHAND_HOME"),
			SDK: os.Getenv("GUI2_GO_SDK"), Modules: os.Getenv("GUI2_GO_MODULES"),
			Authority: os.Getenv("GUI2_AUTHORITY"), QueueState: os.Getenv("GUI2_QUEUE_STATE"), Path: os.Getenv("PATH")}, nil
	}
	if err != nil {
		return r, m, err
	}
	paths := []string{set.Authority}
	if set.SDK != "" || set.Modules != "" {
		paths = append(paths, set.SDK, set.Modules)
	}
	for _, v := range paths {
		if !filepath.IsAbs(v) {
			return r, m, errors.New("absolute paths required for the authority, and for both Go archives or neither; see gui2 prepared --help")
		}
	}
	m, err = set.Merger(p)
	return execution.Runner{Project: p, Bin: own, Settings: set}, m, err
}
