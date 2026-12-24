package sessions

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gui2/internal/project"
)

// Usage is what the journal of a conversation says about its model calls, over
// all its turns. A compaction is a call. Input includes Cached.
type Usage struct {
	Calls                 int
	Input, Cached, Output int64
	Unmeasured            int // answers whose usage the service did not report; not in the tokens
	Unreadable            int // lines of the journal that may have been calls
}

// ErrNoAnswer means that the conversation has begun and no turn of it has ended
// yet, nor has the model answered. So nothing is missing.
var ErrNoAnswer = errors.New("no answer yet")

// ReadUsage only reads, also while the conversation goes on: a last line that
// is still being written is left out. Freehand journals no answer that broke off.
func ReadUsage(ref project.Session) (Usage, error) {
	var u Usage
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
	f, err := os.Open(filepath.Join(dir, "log", "journal.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Stat(dir); e != nil {
			return u, errors.New("the conversation is gone")
		}
		var meta struct{ Status string }
		if e := readJSON(filepath.Join(dir, ".state", "meta.json"), &meta); errors.Is(e, os.ErrNotExist) || e == nil && meta.Status == "" {
			return u, ErrNoAnswer
		}
		return u, errors.New("its journal is gone")
	}
	if err != nil {
		return u, fmt.Errorf("its journal cannot be read: %w", err)
	}
	defer f.Close()
	lines := bufio.NewReader(f)
	for {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return u, nil
		}
		if err != nil {
			return u, fmt.Errorf("its journal cannot be read: %w", err)
		}
		u.add(line)
	}
}

func (u *Usage) add(line []byte) {
	var kind struct{ Kind string }
	if json.Unmarshal(line, &kind) != nil {
		u.Unreadable++
		return
	}
	// A refresh of the cache uses tokens without being a call. One that failed
	// has no usage.
	if kind.Kind != "model_call" && kind.Kind != "cache_keepalive" {
		return
	}
	var e struct {
		OK     *bool
		Input  int64 `json:"input_tokens"`
		Cached int64 `json:"cached_tokens"`
		Output int64 `json:"output_tokens"`
	}
	if json.Unmarshal(line, &e) != nil {
		u.Unreadable++
		return
	}
	if kind.Kind == "model_call" {
		u.Calls++
	} else if e.OK != nil && !*e.OK {
		return
	}
	if e.Input == 0 { // Freehand's word for a missing report: every request has input.
		u.Unmeasured++
	}
	u.Input += e.Input
	u.Cached += e.Cached
	u.Output += e.Output
}
