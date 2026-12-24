package development

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Ran is one request for checks, as it was recorded. Several checks at once are
// one, and so is one that the pool had to start twice.
type Ran struct {
	Run   string
	Queue bool // of the merge queue, else of an implementer
	Typed bool // a command that the project does not name
	// The commit that was checked. Empty if that is not known.
	Revision string
	Started  time.Time `json:",omitzero"`
	Outcome  string    // empty without a result
	Why      string    // the first failure
	Missing  string    // why there is no result, or that it cannot be read
	Checks   []RanCheck
}

type RanCheck struct{ Name, Run, Outcome, Why string }

// MergeCheck is how the merge queue checked one version. Run is the folder of
// its run. Checks is empty if the run was a single check.
type MergeCheck struct {
	Run     string `json:",omitempty"`
	Outcome string
	Checks  []NamedOutcome `json:",omitempty"`
	Reason  string         `json:",omitempty"` // why the outcome is missing, if known
}

type NamedOutcome struct{ Name, Outcome string }

// Recorded is one run as History gives it, except for Queue: History alone
// knows what gates/ names.
func (c GoCheck) Recorded(run string) (Ran, error) {
	if !validRun(run) {
		return Ran{}, errRunName
	}
	return c.ran(run), nil
}

// History lists every run, also those of older builds. Unlike Result it does
// not ask the pool how far one is.
func (c GoCheck) History() ([]Ran, error) {
	entries, err := os.ReadDir(c.Runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	queue := map[string]bool{}
	gates, err := os.ReadDir(filepath.Join(c.Runs, "gates"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, gate := range gates {
		run, err := os.ReadFile(filepath.Join(c.Runs, "gates", gate.Name()))
		if err != nil {
			return nil, err
		}
		queue[string(run)] = true
	}
	var all []Ran
	parts := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		ran := c.ran(entry.Name())
		ran.Queue = ran.Queue || queue[ran.Run]
		delete(queue, ran.Run)
		for _, check := range ran.Checks {
			if check.Run != ran.Run {
				parts[check.Run] = true
			}
		}
		all = append(all, ran)
	}
	for run := range queue {
		all = append(all, Ran{Run: run, Queue: true, Missing: folderGone})
	}
	all = slices.DeleteFunc(all, func(r Ran) bool { return parts[r.Run] })
	slices.SortFunc(all, func(a, b Ran) int {
		if n := a.Started.Compare(b.Started); n != 0 {
			return n
		}
		return strings.Compare(a.Run, b.Run)
	})
	return all, nil
}

const folderGone = "its folder is gone"

func (c GoCheck) ran(run string) Ran {
	ran := Ran{Run: run}
	dir := filepath.Join(c.Runs, run)
	var r Result
	data, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err == nil {
		if err = json.Unmarshal(data, &r); err != nil {
			ran.Missing = "its result cannot be read: " + err.Error()
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if _, err = os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			ran.Missing = folderGone
			return ran
		}
		ran.Missing = "it has no result: still under way, or cut off"
	} else {
		ran.Missing = "its result cannot be read: " + err.Error()
	}
	if ran.Missing != "" {
		q, _, err := c.request(run)
		if err != nil {
			ran.Missing += fmt.Sprintf("; what was asked is not known: %v", err)
			q = new(request)
		}
		r = q.Result
		r.Outcome, r.Failures = "", nil
		for i, p := range r.Parts {
			part, err := os.ReadFile(filepath.Join(c.Runs, p.Run, "result.json"))
			var result Result
			if err == nil && json.Unmarshal(part, &result) == nil {
				r.Parts[i].Outcome, r.Parts[i].Failures = result.Outcome, result.Failures
			} else {
				r.Parts[i].Outcome = ""
			}
		}
	}
	// A run of the queue is linked in gates/ only at its end. Before, it is known
	// by the lack of the key of an implementer's request. A wrong checks.json has
	// none for either.
	keys, _ := filepath.Glob(filepath.Join(dir, "check-*"))
	ran.Queue = len(keys) == 0 && r.Operation != "" && r.Operation != "read "+checksFile
	ran.Revision, ran.Started, ran.Outcome, ran.Why = r.Revision, r.Started, r.Outcome, first(r.Failures)
	for _, p := range r.Parts {
		ran.Checks = append(ran.Checks, RanCheck{p.Check, p.Run, p.Outcome, first(p.Failures)})
	}
	if len(r.Parts) == 0 && r.Operation != "" {
		name := r.Check
		if r.Command == nil {
			name = "go" // Its own result does not say what the project calls it.
			if r.Operation == "read "+checksFile {
				name = checksFile
			}
		}
		ran.Typed = name == ""
		ran.Checks = []RanCheck{{name, run, ran.Outcome, ran.Why}}
	}
	return ran
}

func first(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
