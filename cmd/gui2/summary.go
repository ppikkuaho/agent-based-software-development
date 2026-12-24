package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// figures are what the records, journals and results of checks and long tests hold about the work
// so far. An agent writes a summary from them. A time or number that is not
// known is left out or has the reason beside it. It is never 0.
type figures struct {
	work.History
	Conversations []spent // those of History, with their tokens
	Checks        []development.Ran
	ChecksMissing string       `json:",omitempty"` // why there are no checks
	Trials        []work.Trial // the runs of long tests
}

type spent struct {
	work.Conversation
	Usage   *sessions.Usage `json:",omitempty"`
	Missing string          `json:",omitempty"` // why there is no usage
}

// summary only reads.
func summary(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	s, err := work.Snapshot(p)
	if err != nil {
		return err
	}
	defer s.Close()
	var f figures
	if f.History, err = s.History(); err != nil {
		return err
	}
	if f.Trials, err = s.Trials(); err != nil {
		return err
	}
	f.Conversations = []spent{measured(work.Conversation{Party: work.Party{Role: work.Manager}, Session: &p.Manager})}
	for _, c := range f.History.Conversations {
		f.Conversations = append(f.Conversations, measured(c))
	}
	dir, err := p.ExistingOperations()
	if err == nil {
		f.Checks, err = development.GoCheck{Runs: filepath.Join(dir, "runs")}.History()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.ChecksMissing = err.Error()
	}
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	return e.Encode(f)
}

func measured(c work.Conversation) spent {
	m := spent{Conversation: c}
	if c.Session == nil {
		m.Missing = "its start was never confirmed"
		return m
	}
	u, err := sessions.ReadUsage(*c.Session)
	switch {
	case err != nil:
		m.Missing = err.Error()
	case u.Input == 0 && u.Unmeasured+u.Unreadable > 0:
		m.Missing = fmt.Sprintf("no usage is known: %d answers without a report of it, %d unreadable lines in the journal", u.Unmeasured, u.Unreadable)
	default:
		m.Usage = &u
	}
	return m
}
