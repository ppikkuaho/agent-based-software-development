// Command dev is installed beside the private gui2 binary for ticket shells.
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
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const usage = `dev check [NAME] | dev check [--on mac] [--input NAME]... -- COMMAND... | dev check --background ... | dev result RUN
dev submit REVISION RUN (full commit ID, not HEAD)
dev submit         put the commit of your clean worktree on main; the report is JSON on stdin. It is checked together with
                   the current main, and the command waits for the outcome: merged; refused, with the files in conflict
                   or the failed check, and the ticket is still yours: correct, commit, submit again; or waiting, with
                   the reason: you can end your turn. After a timeout, repeat the command
dev run -- COMMAND...
                   any command with the files of your worktree as they are, also uncommitted ones, without .git: on a worker of
                   the pool that is free or else on this Mac, from an empty environment with Go and the project's modules.
                   Prints what came out. It ends after three times the budget in pipeline.json and does not count for dev submit
dev check          every check that checks.json names at the commit, side by side; dev submit requires a pass of all of
                   them, and all run again before the commit is merged. Without that file: go build, vet and test ./...
                   on Linux. One request is one run; with several checks it lists the parts, each with a run of its own
dev check NAME     one of them; it counts for dev submit only if the project names no other
dev check -- COMMAND...
                   any command at the commit, on Linux or with --on mac on the pool's Mac; it does not count for dev submit
                   it starts without a shell in a clean checkout (one commit, no history), with an empty home, Go and the
                   project's modules but no download, and one CPU; what needs over 2 GiB of memory (Mac: 4) is unavailable
                   --input NAME sends a file of the folder that holds the Go SDK; the command finds it in $OFFLOAD_INPUTS
                   exit 0 is a pass, any other a failure; killed, a full disk or no machine is unavailable, neither of them
checks.json        {"go": {}, "NAME": {"run": ["COMMAND", "ARGUMENT"], "on": "mac", "inputs": ["NAME"]}}
                   {} is the Go check; on and inputs can be left out; every check named is required; a wrong file fails
A check can wait long for a free machine; after a timeout, the same command goes on with that check.
dev check --background ...
                   any of these forms: records the commit and the request, prints the run and returns. Go on, or end your
                   turn: while the check waits or runs you are not reminded of the ticket. dev result RUN shows how far it is.
                   Once it has ended, a message tells you, with a new turn if you have stopped.
                   What you edit or commit meanwhile is not in that check. The same command, with or without --background,
                   names the same run while it is unfinished. It counts for dev submit like any other.
                   A project pause holds back a check that was not sent yet
dev result RUN     the result, or how far the check is
dev wait           after asking with gui2 message: you are not reminded of the ticket until you have taken a message
                   from another agent. Then end the turn; the message gives you a new one. You can check and submit all the same
Ask with gui2 message send planner|coordinator|manager (order, routine operations, user intent).
Submit reads a JSON report on stdin: Changes, Verification, Tests (including prior rationale), Refactoring, Limits, OpenIssues.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	own := args
	if i := slices.Index(args, "--"); i >= 0 {
		own = args[:i] // what follows belongs to the command that is checked
	}
	if len(args) == 0 || slices.Contains(own, "--help") {
		fmt.Println(usage)
		return nil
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
	if err != nil {
		return err
	}
	a := t.Attempt
	w := development.Workspace{Root: t.Root, Base: t.Base}
	if err = w.VerifyShell(); err != nil {
		return err
	}
	dir, err := p.Operations()
	if err != nil {
		return err
	}
	checks := development.GoCheck{SDK: os.Getenv("GUI2_GO_SDK"), Modules: os.Getenv("GUI2_GO_MODULES"), Runs: filepath.Join(dir, "runs")}
	out := json.NewEncoder(os.Stdout)
	switch {
	case args[0] == "wait" && len(args) == 1:
		open, err := store.Wait(t)
		if err != nil {
			return err
		}
		return out.Encode(struct{ Waiting bool }{open})
	case args[0] == "run" && len(args) > 2 && args[1] == "--":
		if err = store.MayRun(a); err != nil {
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
		command := ""
		for _, word := range args[2:] {
			command += "'" + strings.ReplaceAll(word, "'", `'\''`) + "' "
		}
		passed, err := m.RunCommand(t.Root, command, os.Stdout)
		if err == nil && !passed {
			err = errors.New("run: failed")
		}
		return err
	case args[0] == "check":
		background, rest := inBackground(args[1:])
		what, err := asked(rest)
		if err != nil {
			return err
		}
		if err = store.MayRun(a); err != nil {
			return err
		}
		var r development.Result
		if background {
			r, err = checks.Begin(w, what, a.Number)
		} else {
			r, err = checks.Check(w, what)
		}
		if r.Run != "" {
			if e := out.Encode(r); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
		if background && r.Outcome == "unfinished" {
			execution.Continue(p)
			return nil
		}
		if r.Outcome != "pass" {
			return fmt.Errorf("check: %s", r.Outcome)
		}
		return nil
	case args[0] == "result" && len(args) == 2:
		r, err := checks.Result(args[1])
		if err != nil {
			return err
		}
		return out.Encode(r)
	case args[0] == "submit" && len(args) == 1:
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
		if m.Revision, err = w.Pin(); err != nil {
			return err
		}
		if m.Files, err = w.Changes(m.Revision); err != nil {
			return err
		}
		return execution.Submit(p, store, m, os.Stdout)
	case args[0] == "submit" && len(args) == 3:
		sub := work.Submission{Attempt: a, Revision: args[1], Run: args[2]}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		if sub.Report, err = report(data); err != nil {
			return err
		}
		receipt, err := integration.Submit(store, t, checks, sub)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return out.Encode(receipt)
	default:
		return errors.New(usage)
	}
}

// inBackground takes --background out of the options, wherever it stands, but
// never out of the command that is checked.
func inBackground(args []string) (bool, []string) {
	i := slices.Index(args, "--background")
	if end := slices.Index(args, "--"); i < 0 || end >= 0 && end < i {
		return false, args
	}
	return true, slices.Delete(slices.Clone(args), i, i+1)
}

// asked reads nothing for every check the project names, the NAME of one, or
// [--on PLACE] [--input NAME]... -- COMMAND...
func asked(args []string) (development.What, error) {
	var what development.What
	if len(args) == 0 {
		return what, nil
	}
	if len(args) == 1 && args[0] != "" && !strings.HasPrefix(args[0], "-") {
		what.Name = args[0]
		return what, nil
	}
	var c development.Command
	for len(args) > 1 {
		switch args[0] {
		case "--":
			c.Run = args[1:]
			what.Command = &c
			return what, nil
		case "--on":
			if c.On != "" || args[1] == "" {
				return what, errors.New("--on takes one place, once")
			}
			c.On = args[1]
		case "--input":
			c.Inputs = append(c.Inputs, args[1])
		default:
			return what, errors.New(usage)
		}
		args = args[2:]
	}
	return what, errors.New("give the command after --\n" + usage)
}

// report refuses a key it does not know. A submission is final, so the text
// under that key would be lost for good.
func report(data []byte) (r work.Report, err error) {
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return r, d.Decode(&r)
}
