package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gui2/internal/development"
	"gui2/internal/work"
)

// Queue is the local shared landing tool, not a second publisher. Its private
// bare authority is the only writer of main. No deployment or remote setup.
type Queue struct {
	Checkout, Authority, State, Gate string
	Checks                           development.GoCheck
}

// The private Python contract needs patched stock and a built bridge. It
// runs separately from the Linux Go gate, not under ordinary pytest.
const freehandContract = `[collection.manual]
"internal/sessions/freehand/test_context.py" = "Run separately in private patched Freehand with GUI2_TEST_BIN set to the matching bridge"
"internal/sessions/freehand/test_claude.py" = "Run separately in private patched Freehand"
`

// Policy pins one command gate for all paths, including records. Submitted
// code cannot change its own gate. Changing policy requires separate setup.
func (q Queue) Policy() string { return q.goPolicy() + freehandContract }

func (q Queue) goPolicy() string {
	args, _ := json.Marshal([]string{q.Gate, q.Checks.SDK, q.Checks.Modules, q.Checks.Runs})
	return fmt.Sprintf(`version = 1
[repository]
remote = "origin"
authority = %q
state = %q
[environment]
venv = "none"
[train]
gate = "gui2-go"
[suites.gui2-go]
launcher = true
roots = ["**"]
command = %s
`, q.Authority, q.State, args)
}

func output(dir, bin string, args ...string) (string, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	data, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return "", fmt.Errorf("%s: %w: %s", bin, err, exit.Stderr)
	}
	return strings.TrimSuffix(string(data), "\n"), err
}

func (q Queue) preflight(rev string) error {
	if !filepath.IsAbs(q.Authority) || !filepath.IsAbs(q.State) || !filepath.IsAbs(q.Gate) {
		return errors.New("local landing paths required")
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		path, err := output(q.Checkout, "git", args...)
		if err != nil {
			return err
		}
		if path != q.Authority {
			return errors.New("unexpected landing remote")
		}
	}
	local, err := os.ReadFile(filepath.Join(q.Checkout, "landing.toml"))
	if err != nil {
		return err
	}
	// Earlier Go-only queues have no manual entry. Require exact agreement
	// between checkout, authority and candidate for either installed policy.
	if string(local) != q.Policy() && string(local) != q.goPolicy() {
		return errors.New("unexpected checkout landing policy")
	}
	for dir, ref := range map[string]string{q.Authority: "refs/heads/main", q.Checkout: rev} {
		config, err := output(dir, "git", "show", ref+":landing.toml")
		if err != nil {
			return err
		}
		if config != strings.TrimSuffix(string(local), "\n") {
			return errors.New("unqualified landing policy")
		}
	}
	return nil
}

var ErrPending = errors.New("no conclusive queue observation; inspect the original stream before any retry")

// The queue has neither a request nor a result. It writes a result before it
// drops the request, so this is not a moment in between.
var errNowhere = fmt.Errorf("%w: neither a request nor a result", ErrPending)

// Enqueue reserves a single external effect. A lost push response or a crash
// before push is ambiguous. A second call only reconciles the original stream.
// If the client ended by itself and left nothing in the queue, it is certain
// that nothing was offered: a refusal is an observed failure, and a failure of
// the tool gives the reservation back.
func (q Queue) Enqueue(s *work.Store, a work.Attempt) (string, error) {
	if s.Workspace() != q.Checkout {
		return "", work.ErrAuthority
	}
	if prior, err := s.Landing(a); err == nil {
		return q.recover(prior)
	} else if !errors.Is(err, work.ErrNotQueued) {
		return "", err
	}
	r, err := s.Receipt(a)
	if err != nil {
		return "", err
	}
	if r == nil {
		return "", work.ErrAttempt
	}
	if err = q.preflight(r.Revision); err != nil {
		return "", err
	}
	// A manager's shell can resolve a different interpreter than the train.
	// Verify the submit client loads before reserving an external effect.
	// Once reserved, even an apparent startup failure remains ambiguous.
	client, err := exec.LookPath("landing")
	if err != nil {
		return "", err
	}
	if _, err = output(q.Checkout, client, "submit", "--help"); err != nil {
		return "", fmt.Errorf("landing client unavailable before enqueue; check the shell PATH and reconcile the submission: %w", err)
	}
	l, first, err := s.BeginLanding(a)
	if err != nil {
		return "", err
	}
	if !first {
		return q.recover(l)
	}
	args := []string{"submit", "--no-wait", "--as", l.Stream}
	if a.Number > 1 {
		args = append(args, "--front")
	}
	args = append(args, l.Revision)
	id, err := output(q.Checkout, client, args...)
	if err == nil && id != "" {
		return id, nil
	}
	if err != nil && strings.Contains(err.Error(), "merge conflict with main;") {
		return "", s.Observe(a, q.conflict(l.Revision, "", err.Error()))
	}
	recovered, e := q.recover(l)
	if e == nil {
		return recovered, nil
	}
	var exit *exec.ExitError
	if errors.Is(e, errNowhere) && errors.As(err, &exit) && exit.Exited() {
		if exit.ExitCode() != 1 {
			return "", errors.Join(err, s.NotOffered(l))
		}
		base, e := output(q.Authority, "git", "rev-parse", "--verify", "refs/heads/main")
		if e != nil {
			return "", errors.Join(err, e, s.NotOffered(l))
		}
		return "", s.Observe(a, work.Observation{Base: base, Failure: "refused", Evidence: err.Error()})
	}
	return "", errors.Join(err, ErrPending)
}

type queueResult struct {
	ID, Stream, Candidate, Outcome, Tested, Merge, Item, Kind, Reason string
	Failures                                                          []string
}

func (q Queue) result(l work.Landing) (queueResult, error) {
	f, err := os.Open(filepath.Join(q.State, "results.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return queueResult{}, ErrPending
	}
	if err != nil {
		return queueResult{}, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var found queueResult
	for {
		var row queueResult
		if err = dec.Decode(&row); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return queueResult{}, err
		}
		if row.Stream != l.Stream {
			continue
		}
		if row.Candidate != l.Revision || row.ID == "" || found.ID != "" {
			return queueResult{}, errors.New("ambiguous queue history")
		}
		found = row
	}
	if found.ID == "" {
		return found, ErrPending
	}
	return found, nil
}

func (q Queue) recover(l work.Landing) (string, error) {
	if l.Observation != nil {
		return l.Observation.QueueID, nil
	}
	refs, err := output(q.Authority, "git", "for-each-ref", "--format=%(objectname) %(refname)", "refs/queue/"+l.Stream, "refs/queue-front/"+l.Stream)
	if err != nil {
		return "", err
	}
	row, err := q.result(l)
	if err != nil && !errors.Is(err, ErrPending) {
		return "", err
	}
	if refs == "" {
		if err != nil {
			err = errNowhere
		}
		return row.ID, err
	}
	parts := strings.Fields(refs)
	if len(parts) != 2 || parts[0] != l.Revision {
		return "", ErrPending
	}
	id := filepath.Base(parts[1])
	if row.ID != "" && row.ID != id {
		return "", ErrPending
	}
	return id, nil
}
