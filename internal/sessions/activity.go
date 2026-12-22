package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"gui2/internal/project"
)

// Activity reports evidence, not permission to restart. Freehand's shell
// can outlive a session lock. Do not copy tool arguments into recovery data.
type Activity struct {
	Busy            bool
	Status          string
	UnfinishedTools int
}

func Inspect(ref project.Session, root string) (Activity, error) {
	var a Activity
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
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
		Model  string
		Effort string `json:"reasoning_effort"`
	}
	if err = readJSON(filepath.Join(dir, "config.json"), &cfg); err != nil {
		return a, err
	}
	h := Headless{Home: ref.Home, Directory: root, Model: cfg.Model, Effort: cfg.Effort, Resume: &ref}
	if _, err = h.identify(event{Type: "session", ID: ref.ID, Path: dir, Resumed: true}); err != nil {
		return a, err
	}
	var meta struct{ Status string }
	// On a first-turn interruption the tool journal can already exist
	// before the first metadata save. Keep both pieces of evidence.
	metaErr := readJSON(filepath.Join(dir, ".state", "meta.json"), &meta)
	a.Status = meta.Status
	_, transcriptErr := os.Stat(filepath.Join(dir, "transcript.json"))
	return a.withJournal(dir, errors.Join(metaErr, transcriptErr))
}

func (a Activity) withJournal(dir string, prior error) (Activity, error) {
	journal, err := os.Open(filepath.Join(dir, "log", "journal.jsonl"))
	if err != nil {
		return a, errors.Join(prior, err)
	}
	defer journal.Close()
	d := json.NewDecoder(journal)
	for {
		var e struct{ Kind, Tool, Args string }
		if err = d.Decode(&e); errors.Is(err, io.EOF) {
			return a, prior
		} else if err != nil {
			return a, errors.Join(prior, fmt.Errorf("invalid tool journal: %w", err))
		}
		if e.Tool != "bash" {
			continue
		}
		switch e.Kind {
		case "tool_call":
			// Stock journals even invalid calls, before dispatch. A parsed
			// argument object without a string command cannot start bash.
			// An unreadable record is not proof of a rejected call.
			var args map[string]any
			if json.Unmarshal([]byte(e.Args), &args) == nil {
				if _, ok := args["command"].(string); !ok {
					continue
				}
			}
			a.UnfinishedTools++
		case "tool_result":
			a.UnfinishedTools--
		}
		if a.UnfinishedTools < 0 {
			return a, errors.New("unmatched tool result")
		}
	}
}
