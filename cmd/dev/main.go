// Command dev is installed beside the private gui2 binary for ticket shells.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"gui2/internal/development"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const usage = `dev check | dev result RUN | dev submit REVISION RUN
Submit reads a JSON report on stdin: Changes, Verification, Tests (including prior rationale), Refactoring, Limits, OpenIssues.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	session, err := sessions.Worker()
	if err != nil {
		return err
	}
	root := os.Getenv("GUI2_PROJECT")
	n, err := strconv.Atoi(os.Getenv("GUI2_ATTEMPT"))
	if err != nil || !filepath.IsAbs(root) {
		return work.ErrAttempt
	}
	a := work.Attempt{Ticket: os.Getenv("GUI2_TICKET"), Number: n}
	p, err := project.Open(root)
	if err != nil {
		return err
	}
	store, err := work.Open(p)
	if err != nil {
		return err
	}
	defer store.Close()
	t, err := store.Target(a, session)
	if err != nil {
		return err
	}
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
	case args[0] == "check" && len(args) == 1:
		if err = store.MayRun(a); err != nil {
			return err
		}
		r, err := checks.Run(w)
		if r.Run != "" {
			if e := out.Encode(r); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
		if r.Outcome != "pass" {
			return errors.New("check failed")
		}
		return nil
	case args[0] == "result" && len(args) == 2:
		r, err := checks.Result(args[1])
		if err != nil {
			return err
		}
		return out.Encode(r)
	case args[0] == "submit" && len(args) == 3:
		sub := work.Submission{Attempt: a, Revision: args[1], Run: args[2]}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &sub.Report); err != nil {
			return err
		}
		receipt, err := integration.Submit(store, t, checks, sub)
		if err != nil {
			return err
		}
		return out.Encode(receipt)
	default:
		return errors.New(usage)
	}
}
