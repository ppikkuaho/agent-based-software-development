package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"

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
	return execution.Submit(p, s, work.Merge{Who: "outside", Revision: strings.TrimSpace(string(full))}, os.Stdout)
}

// merge makes the first runs last, when what needed the merged tickets has begun.
func merge(workspace string) error {
	return errors.Join(onMain(workspace, merging.Merger.Run), onMain(workspace, merging.Merger.FirstRuns))
}

// long takes second place to whatever else runs here, and so does what it starts.
func long(workspace string) error {
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10); err != nil {
		return err
	}
	return onMain(workspace, merging.Merger.Long)
}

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
	m.MainFails = execution.MainFails(p, s)
	err = do(m, s)
	execution.Continue(p) // What needed the merged tickets can start, or a failure is to be told.
	return err
}
