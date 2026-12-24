package development

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gui2/internal/project"
)

// How far a check is that has no result.
const (
	Unsent   = "not sent yet"
	Sending  = "being sent"
	Waiting  = "waiting for a machine"
	Starting = "starting on a machine"
	Running  = "running"
	Ended    = "ended, not collected yet"
	Unknown  = "unknown" // Why says what is missing
)

// Open is a check under way. All but State and Why is known without the pool.
type Open struct {
	Check   string // the project's name for it, if it has several; empty for a typed command
	Typed   bool
	On      string // "mac", or empty for any Linux machine
	State   string
	Asked   time.Time
	Started time.Time // when it began to run, for the last time; zero if no log says so
	Machine string    // where that was
	Why     string    // why it waits, or why its State is unknown

	// For the exact words of dev result: the job, the pool's own word for its
	// state, and what the pool or its client said beside that.
	job, pool, said string
}

// Worktree lists the checks under way that were asked for in a worktree. Those
// begun in the background during this attempt count also while nobody follows
// them. At the end of ctx it goes without what the pool has not answered.
func (c GoCheck) Worktree(ctx context.Context, root string, attempt int) ([]Open, error) {
	noted := map[string]bool{}
	begun, err := c.Background(root, attempt)
	if err != nil {
		return nil, err
	}
	for _, b := range begun {
		noted[b.Run] = b.Outcome == ""
	}
	return c.open(ctx, noted, func(r *request, key string) (bool, error) {
		if key == "gate" || key == "check-part" {
			return false, nil
		}
		if r.Command != nil && r.Check == "" {
			own, err := requestKey(root, r.Revision, []named{{Command: r.Command}})
			return own == key, err
		}
		checks, err := checksAt(root, r.Revision)
		if err != nil {
			return false, nil // not a commit of this project any more
		}
		requests := [][]named{checks}
		for _, n := range checks {
			requests = append(requests, []named{n})
		}
		return slices.ContainsFunc(requests, func(asked []named) bool {
			own, err := requestKey(root, r.Revision, asked)
			return err == nil && own == key
		}), nil
	})
}

// Merged lists the checks under way that the merge queue asked for at a commit.
func (c GoCheck) Merged(ctx context.Context, revision string) ([]Open, error) {
	return c.open(ctx, nil, func(r *request, key string) (bool, error) { return key == "gate" && r.Revision == revision, nil })
}

// open goes over the runs without a result. One that was cut off stays without
// one for ever, so a run counts only while a process holds its lock: the one
// that asked, or the pool's client, which can outlive it. One that is noted is
// picked up again, so it counts without.
func (c GoCheck) open(ctx context.Context, noted map[string]bool, wanted func(*request, string) (bool, error)) ([]Open, error) {
	entries, err := os.ReadDir(c.Runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // nothing was ever checked
	}
	if err != nil {
		return nil, err
	}
	var under []*request
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		if done, err := c.ended(entry.Name()); err != nil {
			return nil, err
		} else if done {
			continue
		}
		r, key, err := c.request(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue // cut off, or begun, before its request was written
		}
		if err != nil {
			return nil, err
		}
		if ok, err := wanted(r, key); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		set, requests := r.Run, []*request{r}
		if len(r.Parts) > 0 {
			requests = nil
			for _, p := range r.Parts {
				if done, err := c.ended(p.Run); err != nil {
					return nil, err
				} else if done {
					continue
				}
				part, _, err := c.request(p.Run)
				if err != nil {
					return nil, err
				}
				part.Check = p.Check
				requests = append(requests, part)
			}
		}
		asked, err := c.locked(key + ".lock")
		if err != nil {
			return nil, err
		}
		for _, r := range requests {
			followed, err := c.locked(filepath.Join(r.Run, "client.lock"))
			if err != nil {
				return nil, err
			}
			if asked || followed || noted[set] {
				under = append(under, r)
			}
		}
	}
	found := make([]Open, len(under))
	var wait sync.WaitGroup
	for i, r := range under {
		wait.Add(1)
		go func() {
			defer wait.Done()
			found[i] = r.reading(ctx)
		}()
	}
	wait.Wait()
	for i := len(under) - 1; i >= 0; i-- { // The pool can take long, and some have a result by now.
		if done, err := c.ended(under[i].Run); err != nil {
			return nil, err
		} else if done {
			found = slices.Delete(found, i, i+1)
		}
	}
	return found, nil
}

func (c GoCheck) locked(name string) (bool, error) {
	held, err := project.Held(filepath.Join(c.Runs, name))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return held, err
}

var errLate = errors.New("no answer in time")

// begin puts a question to the pool, and the function it returns waits for the
// answer until the end of ctx. A client that is late is left to end by itself:
// even one that only asks tidies up on the pool.
func begin[T any](ctx context.Context, question func() (T, error)) func() (T, error) {
	var value T
	var err error
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		value, err = question()
	}()
	return func() (T, error) {
		select {
		case <-answered:
			return value, err
		case <-ctx.Done():
			var none T
			return none, errLate
		}
	}
}

// reading says how far a request without a result is, for the page and for dev
// result alike. It begins with what is known here, and at the end of ctx goes
// without what the pool has not answered.
func (r *request) reading(ctx context.Context) Open {
	o := Open{Check: r.Check, Typed: r.Command != nil && r.Check == "", State: Unsent, Asked: r.Started}
	if r.Command != nil {
		o.On = r.Command.On
	}
	if r.Stage == "" {
		return o
	}
	logs := r.reconnects()
	for _, name := range append(logs, r.Log) {
		log, _ := os.ReadFile(name)
		o.starts(log)
	}
	free := func() func() (string, error) {
		return begin(ctx, func() (string, error) {
			args := []string{"free"}
			if o.On != "" {
				args = append(args, o.On)
			}
			out, err := exec.Command("offload", args...).Output()
			return string(out), err
		})
	}
	var room func() (string, error)
	if o.Started.IsZero() {
		room = free() // It probably waits, and a slow pool leaves no time for a second question.
	}
	var err error
	id, ok := r.acknowledged()
	switch {
	case ok:
		o.job = id
		o.pool, err = begin(ctx, func() (string, error) { return poolState(id) })()
	case len(logs) > 0: // Its first client never named the job, and a later one found it.
		var row [2]string
		row, err = begin(ctx, func() ([2]string, error) {
			id, state, err := r.listed()
			return [2]string{id, state}, err
		})()
		o.job, o.pool = row[0], row[1]
	default:
		o.State, o.said = Sending, r.transport()
		return o
	}
	switch {
	case err != nil && (errors.Is(err, errPoolExit) || strings.Contains(err.Error(), "job not recorded")):
		o.State, o.pool = Ended, err.Error() // fetched, and removed from the pool
	case errors.Is(err, errLate):
		o.State, o.said = Unknown, err.Error()
		o.Why = "only the answer of the pool of machines is missing, it did not come in time"
	case err != nil:
		o.State, o.said, o.Why = Unknown, err.Error(), "the pool of machines does not answer"
	case strings.HasPrefix(o.pool, "admission unavailable"):
		o.State, o.said, o.Why = Unknown, o.pool, "the pool of machines does not know it at the moment"
	case strings.HasPrefix(o.pool, "not submitted"):
		o.State, o.said = Sending, o.pool
	case strings.HasPrefix(o.pool, "running"):
		o.State = Running
		if o.Started.IsZero() { // The client that wrote the log has gone, or it has just begun.
			log, err := begin(ctx, func() ([]byte, error) { return exec.Command("offload", "log", o.job).Output() })()
			if o.starts(log); err == nil && o.Started.IsZero() {
				o.State = Starting
			}
		}
	case strings.HasPrefix(o.pool, "queued"), strings.HasPrefix(o.pool, "held ("):
		o.State = Waiting
		if room == nil {
			room = free() // The pool has taken it off its machine again.
		}
		if o.said, err = room(); errors.Is(err, errLate) {
			o.Why = "the pool of machines did not say in time why"
		} else if err == nil {
			o.Why = r.room(o.said)
		}
	default:
		o.State = Ended
	}
	return o
}

var jobStart = regexp.MustCompile(`(?m)^offload: start ([0-9T:+-]+) on (.+)$`)

// starts takes the last start from what a job printed. The pool writes the
// time zone without a colon.
func (o *Open) starts(log []byte) {
	for _, start := range jobStart.FindAllSubmatch(log, -1) {
		for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
			if at, err := time.Parse(layout, string(start[1])); err == nil && at.After(o.Started) {
				o.Started, o.Machine = at, string(start[2])
			}
		}
	}
}

var freeRoom = regexp.MustCompile(`(?m)^(\w+): (\d+) of \d+ CPUs(?: and|,) (\d+) of \d+ MiB`)

// room reads what the pool says is free. The reason stays empty if a machine
// has room, because then the job is about to start, or if nothing can be read.
func (r *request) room(free string) string {
	need := 512
	if r.memory() == "2G" {
		need = 2048
	}
	mac := r.Command != nil && r.Command.On == "mac"
	var seen bool
	for _, m := range freeRoom.FindAllStringSubmatch(free, -1) {
		if (m[1] == "mac") != mac {
			continue
		}
		seen = true
		cpus, _ := strconv.Atoi(m[2])
		if memory, _ := strconv.Atoi(m[3]); cpus > 0 && memory >= need {
			return ""
		}
	}
	switch {
	case !seen:
		return ""
	case mac:
		return "the Mac has no room"
	}
	return "no Linux machine has room"
}
