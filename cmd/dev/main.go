// Command dev is installed beside the private gui2 binary for the shells of agents.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const usage = `dev submit         put the commit of your clean worktree on main; the report is JSON on stdin. It is checked together with
                   the current main, and the command waits for the outcome: merged; refused, with the files in conflict
                   or the failed check and the commit of main to merge, and the ticket is still yours: correct, commit,
                   submit again; or waiting, with the reason: you can end your turn. After a timeout, repeat the command
dev run -- COMMAND...
                   any command with the files of your worktree as they are, also uncommitted ones, without .git: on a worker of
                   the pool that is free or else on this Mac, from an empty environment with Go and its modules if the
                   project has given the archives of them; in a Go project without them always on this Mac.
                   $GUI2_INPUTS has the inputs of all checks, so each check can be run here with its command from pipeline.json.
                   Without a ticket, as in a review, it takes the checkout that you call it in, also with your own changes;
                   dev submit and dev wait need a ticket.
                   Prints what came out. It ends after three times the budget in pipeline.json and does not count for dev submit
dev wait           after asking with gui2 message: you are not reminded of the ticket until you have taken a message
                   from another agent. Then end the turn; the message gives you a new one. You can submit all the same
The project names its checks in pipeline.json. gui2 architecture --help lists what it can contain.
Ask with gui2 message send planner|coordinator|manager, with the text on stdin (order, routine operations, user intent).
Submit reads a JSON report on stdin. Each value is a text or a list of texts, never an object:
{"Changes": "...", "Verification": "...", "Tests": ["TestX in x_test.go, new: protects ..., which no other check shows"],
 "Refactoring": "...", "Limits": "...", "OpenIssues": "..."}`

const noCall = `NOTHING WAS DONE: that is no call of dev. The calls are: dev submit, with the report on stdin; dev run -- COMMAND...; dev wait, with nothing behind it. dev --help explains them.`

func main() {
	err := sessions.ThroughDoor("dev", os.Args[1:])
	if err == nil {
		err = run(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	own := args
	if i := slices.Index(args, "--"); i >= 0 {
		own = args[:i] // what follows belongs to the command that is run
	}
	if len(args) == 0 || slices.Contains(own, "--help") {
		fmt.Println(usage)
		return nil
	}
	alone := len(args) == 1 && (args[0] == "wait" || args[0] == "submit")
	if !alone && !(len(args) > 2 && args[0] == "run" && args[1] == "--") {
		return errors.New(noCall)
	}
	session, err := sessions.Worker()
	if err != nil {
		return err
	}
	root := os.Getenv("GUI2_PROJECT")
	if !filepath.IsAbs(root) {
		return work.ErrAttempt
	}
	p, err := project.Open(root)
	if err != nil {
		return err
	}
	store, err := work.Open(p)
	if err != nil {
		return err
	}
	defer store.Close()
	t, err := store.Assigned(session)
	// Not errors.Is: a ticket that was taken away wraps it, and stays refused.
	if err == work.ErrAttempt && args[0] == "run" {
		t.Root, err = development.Here()
	}
	if err != nil {
		return err
	}
	closed, err := development.OpenClosed(p, t.Root)
	if err != nil {
		return err
	}
	a := t.Attempt
	w := development.Workspace{Root: t.Root, Base: t.Base}
	out := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "wait":
		open, err := store.Wait(t)
		if err != nil {
			return err
		}
		return out.Encode(struct{ Waiting bool }{open})
	case "run":
		set, err := execution.ReadSettings(p)
		if err != nil {
			return err
		}
		m, err := set.Merger(p)
		if err != nil {
			return err
		}
		command := ""
		for _, word := range args[2:] {
			command += "'" + strings.ReplaceAll(word, "'", `'\''`) + "' "
		}
		folder := t.Root
		if closed != nil {
			m.Runs = merging.RunsOf(t.Root) // If this is killed, the end of the turn clears it.
			if err = os.MkdirAll(m.Runs, 0700); err != nil {
				return err
			}
			if folder, err = closed.Files(m.Runs); err != nil {
				return err
			}
			defer os.RemoveAll(folder)
			m.FromClosed = true
		}
		passed, err := m.RunCommand(folder, command, os.Stdout)
		if err == nil && !passed {
			err = errors.New("run: failed")
		}
		return err
	default: // submit
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		m := work.Merge{Attempt: a, Who: session.ID}
		if m.Report, err = report(data); err != nil {
			return err
		}
		if m.Report.Blank() {
			return errors.New("submission report required")
		}
		if closed != nil {
			if m.Revision, m.Files, err = closed.HandIn(); err != nil {
				return err
			}
			return execution.Submit(p, store, m, closed.Bring, os.Stdout)
		}
		if m.Revision, err = w.Pin(); err != nil {
			return err
		}
		if m.Files, err = w.Changes(m.Revision); err != nil {
			return err
		}
		return execution.Submit(p, store, m, nil, os.Stdout)
	}
}

// report refuses a key it does not know. What is merged is final, so the text
// under that key would be lost for good.
func report(data []byte) (r work.Report, err error) {
	if err = json.Unmarshal(data, &r); err != nil {
		return r, work.Refusal(&r, err)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return r, d.Decode(&r)
}
