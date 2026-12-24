package development

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// What is asked of Check. The zero value is every check the project names,
// Name is one of them, and Command is any other command.
type What struct {
	Name    string
	Command *Command
}

// named is one check. Command is nil for the Go check, Name is empty for a
// typed command.
type named struct {
	Name    string
	Command *Command
}

func names(checks []named) string {
	var all []string
	for _, n := range checks {
		all = append(all, n.Name)
	}
	return strings.Join(all, ", ")
}

const checksFile = "checks.json"

// errWrongFile is a mistake in the project, so a failed check. It must never
// read as a project that names no checks.
var errWrongFile = errors.New(checksFile + " is wrong")

// checksAt reads which checks the project requires at a commit, from that
// commit and never from a worktree.
func checksAt(repository, revision string) ([]named, error) {
	entry, err := git(repository, "ls-tree", "--full-tree", revision, "--", checksFile)
	if err != nil {
		return nil, err
	}
	if entry == "" {
		return []named{{Name: "go"}}, nil
	}
	// This prints a folder or a link too, and neither is valid JSON.
	text, err := git(repository, "cat-file", "-p", revision+":"+checksFile)
	if err != nil {
		return nil, err
	}
	checks, err := parseChecks([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errWrongFile, err)
	}
	return checks, nil
}

func parseChecks(data []byte) ([]named, error) {
	if !json.Valid(data) {
		var v any
		return nil, fmt.Errorf("not valid JSON: %w", json.Unmarshal(data, &v))
	}
	// Read key by key: a map would silently drop the first of two equal names.
	d := json.NewDecoder(bytes.NewReader(data))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return nil, errors.New("not an object with the names of the checks as its keys")
	}
	var checks []named
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		n := named{Name: key.(string)}
		if n.Name == "" || strings.HasPrefix(n.Name, "-") {
			return nil, fmt.Errorf("%q cannot be the name of a check", n.Name)
		}
		if seen[n.Name] {
			return nil, fmt.Errorf("check %q is named twice", n.Name)
		}
		seen[n.Name] = true
		var entry json.RawMessage
		if err = d.Decode(&entry); err != nil {
			return nil, err
		}
		if n.Command, err = parseCheck(entry); err != nil {
			return nil, fmt.Errorf("check %q: %w", n.Name, err)
		}
		checks = append(checks, n)
	}
	if len(checks) == 0 {
		return nil, errors.New("it names no check; without the file, the Go check is required")
	}
	return checks, nil
}

func parseCheck(entry []byte) (*Command, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(entry, &keys); err != nil || keys == nil {
		return nil, errors.New("not an object; {} is the Go check")
	}
	if len(keys) == 0 {
		return nil, nil
	}
	for key := range keys {
		if key != "run" && key != "on" && key != "inputs" {
			return nil, fmt.Errorf("unknown key %q; there are run, on and inputs", key)
		}
	}
	var c Command
	if err := json.Unmarshal(entry, &c); err != nil {
		return nil, err
	}
	if keys["run"] == nil {
		return nil, errors.New("it has no run; only {} is the Go check")
	}
	if on, given := keys["on"]; given && string(on) != `"mac"` {
		return nil, fmt.Errorf("unknown place %s: mac, or leave it out for any Linux machine", on)
	}
	c.Inputs = once(c.Inputs)
	return &c, c.valid()
}

// Check is the worker operation: it runs what is asked at the commit, or goes
// on with the same request that was cut off. One request gives one run.
func (c GoCheck) Check(w Workspace, what What) (Result, error) {
	revision, checks, err := c.resolve(w, what)
	if errors.Is(err, errWrongFile) {
		return c.wrong(revision, err)
	}
	if err != nil {
		return Result{}, err
	}
	return c.worker(w, revision, checks)
}

// resolve finds the commit and the checks that are asked for there.
func (c GoCheck) resolve(w Workspace, what What) (string, []named, error) {
	revision, err := w.Pin()
	if err != nil {
		return "", nil, err
	}
	if what.Command != nil {
		command := *what.Command
		command.Inputs = once(command.Inputs)
		// Nobody has recorded this request, so refuse it without a run.
		if _, err = c.inputs(&command); err != nil {
			return "", nil, err
		}
		return revision, []named{{Command: &command}}, nil
	}
	checks, err := checksAt(w.Root, revision)
	if err != nil {
		return revision, nil, err
	}
	if what.Name != "" {
		var one []named
		for _, n := range checks {
			if n.Name == what.Name {
				one = []named{n}
			}
		}
		if one == nil {
			return "", nil, fmt.Errorf("the project names no check %q at %s, only %s; dev check -- COMMAND runs any command", what.Name, revision, names(checks))
		}
		checks = one
	}
	return revision, checks, nil
}

// Gate runs every check named at the merged commit, always anew. The first
// failure, or the end of ctx, stops the other jobs. It writes what the jobs
// print to out, and in the file waiting which check waits, where and why.
func (c GoCheck) Gate(ctx context.Context, w Workspace, waiting string, out io.Writer) (Result, error) {
	revision, err := w.Pin()
	if err != nil {
		return Result{}, err
	}
	checks, err := checksAt(w.Root, revision)
	if errors.Is(err, errWrongFile) {
		return c.wrong(revision, err)
	}
	if err != nil {
		return Result{}, err
	}
	r, err := c.create(revision, checks, "gate")
	if err != nil {
		return Result{}, err
	}
	parts := slices.Clone(r.Parts) // complete writes to its own
	if len(parts) == 0 {
		parts = []Part{{Check: checks[0].Name, Run: r.Run}}
	}
	ended, relayed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(relayed)
		c.relay(parts, waiting, out, ended)
	}()
	result, err := c.complete(ctx, w, r, "gate", false)
	close(ended)
	<-relayed
	return result, err
}

// wrong is the result for a commit whose checks cannot be known.
func (c GoCheck) wrong(revision string, reason error) (Result, error) {
	r := &request{Result: Result{Revision: revision, Operation: "read " + checksFile, Outcome: "fail", Failures: []string{reason.Error()}}}
	if err := c.begin(r, "gate"); err != nil {
		return Result{}, err
	}
	return finish(filepath.Join(c.Runs, r.Run), r.Result, nil)
}

// Passing requires a pass for exactly this commit that covers every check
// named there, with the definitions and input files of today. Landing still
// checks its own tip.
func (c GoCheck) Passing(repository, run, revision string) error {
	r, err := c.Result(run)
	if err != nil {
		return err
	}
	checks, err := checksAt(repository, revision)
	if err != nil {
		return err
	}
	if r.Revision != revision {
		return fmt.Errorf("%s: %s for %s; missing is a pass of %s for %s; run dev check", run, r.Outcome, r.Revision, names(checks), revision)
	}
	covering, err := c.covering(r, checks)
	if err != nil {
		return fmt.Errorf("%s: %w; run dev check", run, err)
	}
	for i, part := range covering {
		if err = c.sameInputs(part); err != nil {
			return fmt.Errorf("%s: check %s: %w; run dev check", run, checks[i].Name, err)
		}
	}
	return nil
}

// Published corroborates an already published result against the checks named
// at its commit and the inputs returned by the pool, not the script or the SDK
// of today. It cannot authorize reuse.
func (c GoCheck) Published(repository string, r Result) error {
	checks, err := checksAt(repository, r.Revision)
	if err != nil {
		return err
	}
	tree, err := git(repository, "rev-parse", r.Revision+"^{tree}")
	if err != nil {
		return err
	}
	covering, err := c.covering(r, checks)
	if err != nil {
		return fmt.Errorf("no passing gate for the published commit: %w", err)
	}
	for i, part := range covering {
		if err = c.returned(part, tree); err != nil {
			return fmt.Errorf("check %s: %w", checks[i].Name, err)
		}
	}
	return nil
}

// covering finds the passed result of each check, in the same order, or names
// the check that is missing, has changed or did not pass.
func (c GoCheck) covering(r Result, checks []named) ([]Result, error) {
	runs := map[string]Result{}
	for _, part := range r.Parts {
		result, err := c.Result(part.Run)
		if err != nil {
			return nil, fmt.Errorf("check %s: %w", part.Check, err)
		}
		if result.Revision != r.Revision {
			return nil, fmt.Errorf("check %s was run at %s", part.Check, result.Revision)
		}
		runs[part.Check] = result
	}
	what := "it"
	if len(r.Parts) == 0 {
		switch {
		case r.Command == nil:
			// The Go check has no name in its own result, as before there were names.
			for _, n := range checks {
				if n.Command == nil {
					runs[n.Name] = r
					break
				}
			}
		case r.Command != nil && r.Check == "":
			what = "a typed command, which"
		case r.Command != nil:
			runs[r.Check] = r
		}
	}
	var all []Result
	var missing []string
	for _, n := range checks {
		result, ok := runs[n.Name]
		if !ok {
			missing = append(missing, n.Name)
			continue
		}
		if !reflect.DeepEqual(result.Command, n.Command) {
			return nil, fmt.Errorf("the definition of check %s has changed", n.Name)
		}
		if result.Outcome != "pass" {
			return nil, fmt.Errorf("check %s: %s", n.Name, result.Outcome)
		}
		all = append(all, result)
	}
	if r.Outcome != "pass" {
		return nil, fmt.Errorf("%s: %s", r.Outcome, strings.Join(r.Failures, "; "))
	}
	if missing != nil {
		return nil, fmt.Errorf("%s does not cover %s", what, strings.Join(missing, ", "))
	}
	return all, nil
}
