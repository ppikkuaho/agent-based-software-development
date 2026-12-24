package main

import (
	"os"
	"os/exec"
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
	return execution.Submit(p, s, work.Merge{Who: "outside", Revision: strings.TrimSpace(string(full))}, os.Stdout)
}

func merge(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	set, err := execution.ReadSettings(p)
	if err != nil {
		return err
	}
	m, err := merging.New(p, set.Authority, set.Modules, set.Path)
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	err = m.Run(s)
	execution.Continue(p) // What needed the merged tickets can start.
	return err
}
