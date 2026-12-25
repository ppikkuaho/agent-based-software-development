package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"gui2/internal/project"
)

// Activity reports evidence, not permission to restart. Freehand's shell
// can outlive a session lock. Do not copy tool arguments into recovery data.
type Activity struct {
	Busy   bool
	Status string
	// CutOff are the output files of commands that ran when the session's
	// process ended. They may still run, which Freehand does not say.
	CutOff []string `json:",omitempty"`
}

// Gone begins the reason why nothing reaches a session that was deleted.
const Gone = "this session no longer exists on this machine"

// Unanswered begins the reason why a turn ended without its work while its
// model answers nobody: the plan is used up, the login is gone, there is no
// connection or the service fails. It says nothing about the agent.
const Unanswered = "Its model cannot answer now"

// IsUnanswered recognises such a reason, also in the words of earlier builds.
func IsUnanswered(reason string) bool {
	return strings.HasPrefix(reason, Unanswered) || strings.HasPrefix(reason, "Claude cannot answer now")
}

// HasProcess says that a process has the session. Without a lock file none has.
func HasProcess(ref project.Session) (bool, error) {
	busy, err := project.Held(filepath.Join(ref.Home, "sessions", ref.ID, ".state", "session.lock"))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return busy, err
}

// WasCutOff says that a turn of the session has begun and not ended, and that
// no process has the session. A first turn without an answer has no status yet.
// The turn can end meanwhile, so the lock comes before the status.
func WasCutOff(ref project.Session) (bool, error) {
	state := filepath.Join(ref.Home, "sessions", ref.ID, ".state")
	if _, err := os.Stat(state); errors.Is(err, os.ErrNotExist) {
		return false, nil // It was deleted.
	}
	busy, err := HasProcess(ref)
	if busy || err != nil {
		return false, err
	}
	status, err := lastStatus(state)
	return err == nil && (status == "" || status == "running"), err
}

// InTurn says that a turn of the session is running. A window without one has a
// process too, but another status.
func InTurn(ref project.Session) (bool, error) {
	busy, err := HasProcess(ref)
	if !busy || err != nil {
		return false, err
	}
	status, err := lastStatus(filepath.Join(ref.Home, "sessions", ref.ID, ".state"))
	return status == "running", err
}

// Noted is when Freehand last wrote down how the session stands, which it does
// in each turn. It is zero if that cannot be told.
func Noted(ref project.Session) (at time.Time) {
	if info, err := os.Stat(filepath.Join(ref.Home, "sessions", ref.ID, ".state", "meta.json")); err == nil {
		at = info.ModTime()
	}
	return at
}

// LastError is why the last turn of the session ended with an error, in
// Freehand's words. It is empty if it did not, or if that cannot be told.
// Freehand notes a turn only at its first answer, but saves the transcript
// before that. So after a newer transcript the reason is an old one: a later
// turn was killed.
func LastError(ref project.Session) string {
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
	var meta struct {
		Status  string
		Summary string `json:"finish_summary"`
	}
	err := readJSON(filepath.Join(dir, ".state", "meta.json"), &meta)
	info, missing := os.Stat(filepath.Join(dir, "transcript.json"))
	if err != nil || missing != nil || meta.Status != "error" || info.ModTime().After(Noted(ref)) {
		return ""
	}
	return meta.Summary
}

// lastStatus is empty until Freehand has written one.
func lastStatus(state string) (string, error) {
	var meta struct{ Status string }
	err := readJSON(filepath.Join(state, "meta.json"), &meta)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return meta.Status, err
}

func Inspect(ref project.Session, root string) (Activity, error) {
	var a Activity
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
	// Whoever wrote to this session reads this as the reason it was not taken.
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return a, fmt.Errorf(Gone+": %s is gone", dir)
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return a, err
	}
	if actual != dir {
		return a, errors.New("session directory changed")
	}
	f, err := os.Open(filepath.Join(dir, ".state", "session.lock"))
	if err != nil {
		return a, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		a.Busy = true
		return a, nil
	}
	if err != nil {
		return a, err
	}
	var cfg struct {
		Model, Connection string
		Effort            string `json:"reasoning_effort"`
	}
	if err = readJSON(filepath.Join(dir, "config.json"), &cfg); err != nil {
		return a, err
	}
	h := Headless{Home: ref.Home, Directory: root, Model: cfg.Model, Effort: cfg.Effort, Connection: cfg.Connection, Resume: &ref}
	if _, err = h.identify(event{Type: "session", ID: ref.ID, Path: dir, Resumed: true}); err != nil {
		return a, err
	}
	var meta struct{ Status string }
	// Freehand saves the task before the first request, a journal from the
	// first answer on, and a status when a turn ends. Without a status the
	// first turn was cut short. What the journal shows still counts.
	metaErr := readJSON(filepath.Join(dir, ".state", "meta.json"), &meta)
	if errors.Is(metaErr, os.ErrNotExist) {
		metaErr = nil
	}
	a.Status = meta.Status
	_, transcriptErr := os.Stat(filepath.Join(dir, "transcript.json"))
	return a.withJournal(dir, errors.Join(metaErr, transcriptErr))
}

func (a Activity) withJournal(dir string, prior error) (Activity, error) {
	journal, err := os.Open(filepath.Join(dir, "log", "journal.jsonl"))
	if errors.Is(err, os.ErrNotExist) && a.Status == "" {
		return a, prior // No answer yet, so no command either.
	}
	if err != nil {
		return a, errors.Join(prior, err)
	}
	defer journal.Close()
	// Freehand 5415e45 journals requests before validation. Only dispatch
	// opens log/outputs/tNNN_cK.txt, before Popen. So only a request with such
	// a file and nothing after it was running when the process ended. What was
	// cut off before the last turn, that turn has been told.
	d := json.NewDecoder(journal)
	pending := map[string]bool{}
	position := 0
	for {
		var e struct {
			Kind, Tool, Output string
			Turn               int
		}
		if err = d.Decode(&e); errors.Is(err, io.EOF) {
			for name := range pending {
				path := filepath.Join(dir, "log", "outputs", name)
				if _, err := os.Stat(path); err == nil {
					a.CutOff = append(a.CutOff, path)
				}
			}
			slices.Sort(a.CutOff)
			return a, prior
		} else if err != nil {
			return a, errors.Join(prior, fmt.Errorf("invalid tool journal: %w", err))
		}
		switch e.Kind {
		case "model_call":
			clear(pending)
			position = 0
		case "tool_call":
			position++
			if e.Tool == "bash" {
				pending[fmt.Sprintf("t%03d_c%d.txt", e.Turn, position)] = true
			}
		case "tool_result":
			if e.Tool != "bash" {
				continue
			}
			name := filepath.Base(e.Output)
			if !pending[name] {
				return a, errors.Join(prior, errors.New("unmatched tool result"))
			}
			delete(pending, name)
		case "user", "interrupt", "tool_result_repair", "finish":
			clear(pending)
		}
	}
}
