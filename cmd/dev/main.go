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
	"strconv"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/integration"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const usage = `dev check | dev result RUN | dev submit REVISION RUN (full commit ID, not HEAD)
dev check          go build, vet and test ./... on Linux, for the commit; the same check runs again before it is merged
                   it can wait long for a free machine; after a timeout, the same command goes on with that check
dev wait MESSAGE    keep this assignment until a message you sent is answered, then end the turn
Ask with gui2 message send planner|coordinator|manager (order, routine operations, user intent).
Submit reads a JSON report on stdin: Changes, Verification, Tests (including prior rationale), Refactoring, Limits, OpenIssues.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || slices.Contains(args, "--help") {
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
	case args[0] == "wait" && len(args) == 2:
		message, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		open, err := store.Wait(t, message)
		if err != nil {
			return err
		}
		return out.Encode(struct{ Waiting bool }{open})
	case args[0] == "check" && len(args) == 1:
		if err = store.MayRun(a); err != nil {
			return err
		}
		r, err := checks.Check(w)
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
