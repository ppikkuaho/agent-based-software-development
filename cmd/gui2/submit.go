package main

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"

	"gui2/internal/execution"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

// submit puts a commit without a ticket in line, for anyone who works outside
// of one.
func submit(workspace, revision string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	cmd := exec.Command("git", "rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
	cmd.Dir, cmd.Stderr = p.Workspace, os.Stderr
	full, err := cmd.Output()
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	who := work.Outside
	if actor, _, err := conversation(); err == nil {
		all, err := s.Peers(project.Session{}, true)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(all, func(p work.Peer) bool { return p.Session == actor.ID }) {
			who = actor.ID // as dev submit records it
		}
	}
	return execution.Submit(p, s, work.Merge{Who: who, Revision: strings.TrimSpace(string(full))}, nil, os.Stdout)
}

// merge makes the first runs last, when what needed the merged tickets has begun.
func merge(workspace string) error {
	return errors.Join(onMain(workspace, merging.Merger.Run), onMain(workspace, merging.Merger.FirstRuns))
}

func long(workspace string) error { return onMain(workspace, merging.Merger.Long) }

func onMain(workspace string, do func(merging.Merger, *work.Store) error) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	set, err := execution.ReadSettings(p)
	if err != nil {
		return err
	}
	m, err := set.Merger(p)
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	m.MainFails, m.LongFails = execution.MainFails(p, s), execution.LongFails(p, s)
	err = do(m, s)
	execution.Continue(p) // What needed the merged tickets can start, or a failure is to be told.
	return err
}
