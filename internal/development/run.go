package development

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Part is one of several checks in one run. Its own run has the whole result.
type Part struct {
	Check, Run, On, Outcome string
	State                   string `json:",omitempty"`
	Exit                    *int   `json:",omitempty"`
	Passed, Failed          *int   `json:",omitempty"` // of the Go check
	Started                 time.Time
	Duration                time.Duration
	Failures, LastLines     []string `json:",omitempty"`
	Log                     string
}

func (c GoCheck) part(name string, r Result) Part {
	p := Part{Check: name, Run: r.Run, On: r.Command.place(), Outcome: r.Outcome, State: r.State, Exit: r.Exit,
		Started: r.Started, Duration: r.Duration, Failures: r.Failures, LastLines: r.LastLines, Log: r.Log}
	if r.Command == nil && r.Outcome != "unfinished" {
		p.Passed, p.Failed = &r.Passed, &r.Failed
		p.LastLines = c.goLines(r)
	}
	return p
}

// place is where the check runs, in words. No command is the Go check.
func (what *Command) place() string {
	if what != nil && what.On != "" {
		return what.On
	}
	return "any Linux machine"
}

// create records a request. One check is a run without parts, whose result
// looks as it did before a project could name several.
func (c GoCheck) create(revision string, checks []named, key string) (*request, error) {
	one := func(n named) *request {
		r := &request{Result: Result{Revision: revision, Operation: "Linux Go build, vet and test ./...", Outcome: "unavailable"}}
		if n.Command != nil {
			r.Check, r.Command, r.Operation = n.Name, n.Command, "command on "+n.Command.place()
		}
		return r
	}
	if len(checks) == 1 {
		r := one(checks[0])
		return r, c.begin(r, key)
	}
	set := &request{Result: Result{Revision: revision, Operation: "checks " + names(checks), Outcome: "unavailable"}}
	own := "gate"
	if key != own {
		own = "check-part" // found through its set, never as a request of its own
	}
	for _, n := range checks {
		r := one(n)
		if err := c.begin(r, own); err != nil {
			return nil, err
		}
		set.Parts = append(set.Parts, Part{Check: n.Name, Run: r.Run})
	}
	return set, c.begin(set, key)
}

func (c GoCheck) begin(r *request, key string) error {
	if !filepath.IsAbs(c.Runs) {
		return errors.New("absolute evidence directory required")
	}
	if err := os.MkdirAll(c.Runs, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(c.Runs, "run-")
	if err != nil {
		return err
	}
	r.Run, r.Started = filepath.Base(dir), time.Now()
	return r.save(dir, key)
}

// requestKey names a request, so that a repeat of it in the same worktree finds it.
func requestKey(root, revision string, checks []named) (string, error) {
	subject := []byte(root + "\x00" + revision)
	if len(checks) > 1 || checks[0].Command != nil {
		data, err := json.Marshal(checks)
		if err != nil {
			return "", err
		}
		subject = append(append(subject, 0), data...)
	}
	return fmt.Sprintf("check-%x", sha256.Sum256(subject)), nil
}

// worker runs a request, or goes on with the same one. A shell timeout can
// leave the original jobs on the pool; collect them before considering new ones.
func (c GoCheck) worker(w Workspace, revision string, checks []named) (Result, error) {
	lock, r, key, err := c.claim(w, revision, checks)
	if lock == nil {
		if key == "" {
			return Result{}, err
		}
		return c.followed(key, revision, err)
	}
	defer lock.Close()
	if err != nil {
		return Result{}, err
	}
	return c.complete(context.Background(), w, r, key, true)
}

// claim takes the lock of a request and finds its unfinished run, or records a
// new one. Without a lock but with a key, another process holds it.
func (c GoCheck) claim(w Workspace, revision string, checks []named) (lock *os.File, r *request, key string, err error) {
	if !filepath.IsAbs(c.Runs) {
		return nil, nil, "", errors.New("absolute evidence directory required")
	}
	if err = os.MkdirAll(c.Runs, 0700); err != nil {
		return nil, nil, "", err
	}
	if key, err = requestKey(w.Root, revision, checks); err != nil {
		return nil, nil, "", err
	}
	if lock, err = lockCheck(filepath.Join(c.Runs, key+".lock")); err != nil {
		return nil, nil, key, err
	}
	if r, err = c.pending(key, revision); err != nil {
		return lock, nil, key, err
	}
	if r != nil {
		// The parts of one pass must all be of today's definitions and inputs.
		if err = c.outdated(r); errors.Is(err, errChanged) {
			if err = c.abandon(r, err); err != nil {
				return lock, nil, key, err
			}
			r = nil
		}
	}
	err = nil // What else is wrong with the request, its run will say.
	if r == nil {
		r, err = c.create(revision, checks, key)
	}
	return lock, r, key, err
}

// outdated returns errChanged if anything of the request was sent with another
// script or other inputs than it would be now.
func (c GoCheck) outdated(r *request) error {
	if len(r.Parts) == 0 {
		if r.Stage == "" {
			return nil
		}
		return c.sameInputs(r.Result)
	}
	for _, p := range r.Parts {
		part, _, err := c.request(p.Run)
		if err != nil {
			return err
		}
		if err = c.outdated(part); errors.Is(err, errChanged) {
			return fmt.Errorf("check %s: %w", p.Check, err)
		}
	}
	return nil
}

func (c GoCheck) abandon(r *request, reason error) error {
	for _, p := range r.Parts {
		if got, err := c.ended(p.Run); err != nil {
			return err
		} else if got {
			continue
		}
		part, _, err := c.request(p.Run)
		if err == nil {
			err = c.giveUp(part, reason)
		}
		if err != nil {
			return err
		}
	}
	return c.giveUp(r, reason)
}

func (c GoCheck) ended(run string) (bool, error) {
	_, err := os.Stat(filepath.Join(c.Runs, run, "result.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// complete sends or collects everything of a request and waits for it. A
// worker sees every check to its end. For the gate the first failure decides.
func (c GoCheck) complete(ctx context.Context, w Workspace, r *request, key string, worker bool) (Result, error) {
	dir := filepath.Join(c.Runs, r.Run)
	if len(r.Parts) == 0 {
		if r.Stage != "" {
			result, collected, err := c.resume(ctx, r)
			if !collected && err == nil {
				err = fmt.Errorf("%s was given up: its inputs %w; repeat the same command", r.Run, errChanged)
			}
			return result, err
		}
		return finish(dir, r.Result, c.launch(ctx, w, dir, r, key, worker))
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	problems := make([]error, len(r.Parts))
	var wait sync.WaitGroup
	for i, p := range r.Parts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if done, err := c.ended(p.Run); done || err != nil {
				problems[i] = err
				return
			}
			part, own, err := c.request(p.Run)
			if err != nil {
				problems[i] = err
				return
			}
			result, err := c.complete(ctx, w, part, own, worker)
			if !worker && result.Outcome == "fail" {
				cancel(fmt.Errorf("stopped, because check %s failed", p.Check))
			}
			problems[i] = err
		}()
	}
	wait.Wait()
	var open error
	outcomes := map[string]int{}
	r.Failures = nil
	for i, p := range r.Parts {
		// What was recorded decides, not what this process was told.
		result, err := c.Result(p.Run)
		if err != nil || result.Outcome == "unfinished" {
			open = errors.Join(open, fmt.Errorf("check %s: %w", p.Check, errors.Join(problems[i], err)))
		}
		r.Parts[i] = c.part(p.Check, result)
		r.Parts[i].Run = p.Run
		outcomes[result.Outcome]++
		if result.Outcome != "pass" {
			for _, line := range result.Failures[:min(1, len(result.Failures))] {
				r.Failures = append(r.Failures, p.Check+": "+line)
			}
		}
	}
	switch {
	case outcomes["fail"] > 0:
		r.Outcome = "fail"
	case outcomes["pass"] == len(r.Parts):
		r.Outcome = "pass"
	default:
		r.Outcome = "unavailable"
	}
	if open != nil {
		// A repeat goes on with what is open, so there is no result yet.
		r.Outcome = "unavailable"
		return r.Result, open
	}
	return finish(dir, r.Result, nil)
}

func (c GoCheck) unfinishedSet(r Result) (Result, error) {
	r.Outcome, r.Duration = "unfinished", time.Since(r.Started)
	var states []string
	for i, p := range r.Parts {
		part, err := c.Result(p.Run)
		if err != nil {
			return Result{}, err
		}
		r.Parts[i] = c.part(p.Check, part)
		state := part.Outcome
		if part.State != "" {
			state = part.State
		}
		states = append(states, p.Check+": "+state)
	}
	r.State = strings.Join(states, "; ")
	return r, nil
}

// FailedRun is the run that shows why r failed: the first part that did, or r.
func (r Result) FailedRun() string {
	for _, p := range r.Parts {
		if p.Outcome == "fail" {
			return p.Run
		}
	}
	return r.Run
}

// goLines are the last lines Go printed. Its test log is a stream of events,
// and after a failure only those of the packages that failed are of interest.
func (c GoCheck) goLines(r Result) []string {
	job, _, _ := strings.Cut(r.Environment, "\n")
	out := filepath.Join(c.Runs, r.Run, filepath.Base(job), "out")
	phase, err := os.ReadFile(filepath.Join(out, "phase"))
	if job == "" || err != nil {
		log, _ := os.ReadFile(r.Log)
		return lastLines(string(log), 20)
	}
	log, err := os.ReadFile(filepath.Join(out, strings.TrimSpace(string(phase))+".log"))
	if err != nil {
		return nil
	}
	type event struct{ Action, Package, Test, Output string }
	var events []event
	failed := map[string]bool{}
	for d := json.NewDecoder(strings.NewReader(string(log))); ; {
		var e event
		if err = d.Decode(&e); err != nil {
			break
		}
		events = append(events, e)
		if e.Action == "fail" {
			failed[e.Package] = true
		}
	}
	if !errors.Is(err, io.EOF) {
		return lastLines(string(log), 20) // of go build or go vet
	}
	var text strings.Builder
	for _, e := range events {
		if e.Action == "build-output" || len(failed) == 0 || failed[e.Package] {
			text.WriteString(e.Output)
		}
	}
	return lastLines(text.String(), 20)
}

// look is how often the gate reads what its jobs printed. The shortest limit
// the queue can have for silence is one minute.
var look = 15 * time.Second

// relay passes on what the jobs print, so that the queue sees a check at work,
// and keeps in the file waiting why a silent one waits for a machine.
func (c GoCheck) relay(parts []Part, waiting string, out io.Writer, ended <-chan struct{}) {
	read := map[string]int64{}
	last, said := "", ""
	say := func(text string) {
		if waiting == "" || text == said {
			return
		}
		var err error
		if text == "" {
			err = os.Remove(waiting)
		} else {
			err = os.WriteFile(waiting, []byte(text+"\n"), 0600)
		}
		if err != nil {
			fmt.Fprintln(out, "gui2-gate: the queue cannot see the wait:", err)
		}
		said = text
	}
	pass := func(p Part) (heard bool) {
		logs, _ := filepath.Glob(filepath.Join(c.Runs, p.Run, "reconnect-*.log"))
		for _, name := range append([]string{filepath.Join(c.Runs, p.Run, "transport.log")}, logs...) {
			f, err := os.Open(name)
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(io.NewSectionReader(f, read[name], 1<<62))
			f.Close()
			if len(data) == 0 {
				continue
			}
			read[name] += int64(len(data))
			if heard = true; last != p.Check {
				last = p.Check
				fmt.Fprintf(out, "\n--- %s (%s)\n", p.Check, p.Run)
			}
			out.Write(data)
		}
		return heard
	}
	tick := time.NewTicker(look)
	defer tick.Stop()
	for {
		select {
		case <-ended:
			say("")
			for _, p := range parts {
				pass(p)
			}
			return
		case <-tick.C:
		}
		var waits []string
		for _, p := range parts {
			if pass(p) {
				continue
			}
			if r, err := c.Result(p.Run); err == nil && r.waits {
				waits = append(waits, p.Check+": "+r.State)
			}
		}
		slices.Sort(waits)
		say(strings.Join(waits, "\n"))
	}
}
