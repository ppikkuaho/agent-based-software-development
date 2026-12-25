package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gui2/internal/project"
)

// Headless uses stock Freehand's JSON events. No screen scraping, session
// discovery by recency, synthetic trust or changes to shared settings.
type Headless struct {
	Home, Directory, Model, Effort string
	// These are of one turn, and nothing keeps them. Each turn gets its own.
	Binary string   `json:"-"`
	Env    []string `json:"-"`
	// Connection is the name of the login in Freehand's home that a new
	// conversation asks and keeps. Empty means Claude, see Refused.
	Connection string `json:",omitempty"`
	Resume     *project.Session
	// Freehand has it too, so it is free only when both have ended. The commands
	// of the agent do not get it.
	Held *os.File `json:"-"`
}

type Outcome struct {
	// ProcessStarted is a fact of this Start call only. Never infer a
	// non-start by reloading a result or by missing the first session event.
	ProcessStarted                 bool `json:"-"`
	Session                        project.Session
	Model, Effort, Status, Summary string
	Usage                          json.RawMessage
}

// event has the fields of the two kinds that count, session and result. Others
// use the same names for other things.
type event struct {
	Type, ID, Path, Session, Model, Status, Summary string
	Resumed                                         bool
	Usage                                           json.RawMessage
}

func (h Headless) identify(e event) (project.Session, error) {
	if e.Type != "session" || e.Resumed != (h.Resume != nil) || e.ID == "" || filepath.Base(e.ID) != e.ID || e.ID == "." || e.ID == ".." {
		return project.Session{}, errors.New("unexpected Freehand session selection")
	}
	if h.Resume != nil && (h.Resume.ID != e.ID || h.Resume.Home != h.Home) {
		return project.Session{}, errors.New("wrong original Freehand session")
	}
	path := filepath.Join(h.Home, "sessions", e.ID)
	actual, err := filepath.EvalSymlinks(e.Path)
	if err != nil {
		return project.Session{}, err
	}
	if actual != path {
		return project.Session{}, errors.New("unexpected Freehand session path")
	}
	var meta struct {
		ID, Cwd     string
		Interactive *bool
	}
	if err = readJSON(filepath.Join(path, "session.json"), &meta); err != nil {
		return project.Session{}, err
	}
	var cfg struct {
		Model, Workdir, Connection string
		Effort                     string `json:"reasoning_effort"`
	}
	if err = readJSON(filepath.Join(path, "config.json"), &cfg); err != nil {
		return project.Session{}, err
	}
	if meta.ID != e.ID || meta.Interactive == nil || *meta.Interactive || meta.Cwd != h.Directory || cfg.Workdir != h.Directory || cfg.Model != h.Model || cfg.Effort != h.Effort {
		return project.Session{}, fmt.Errorf("headless session mismatch: %s, %s, %s, %s", meta.ID, cfg.Workdir, cfg.Model, cfg.Effort)
	}
	if cfg.Connection != h.Connection {
		return project.Session{}, fmt.Errorf("the conversation has the login %q, not %q", cfg.Connection, h.Connection)
	}
	return project.Session{Home: h.Home, ID: e.ID}, nil
}

// ErrNoSession means that Freehand gave no first event. It gives that before it
// asks the model or runs a command, so no conversation has begun.
var ErrNoSession = errors.New("no session event")

// StartFailure means that no process began: Refused, or cmd.Start itself
// failed. Or Freehand refused, before it made a conversation or sent anything,
// and said why: then Refusal is true, and the build is not at fault. It is not
// for a running process that returned an error or failed to identify its session.
type StartFailure struct {
	cause   error
	Refusal bool
}

func (e *StartFailure) Error() string { return e.cause.Error() }
func (e *StartFailure) Unwrap() error { return e.cause }

// Refusal is a start that is refused for a reason of its own.
func Refusal(reason string) error { return &StartFailure{errors.New(reason), true} }

// Refused says why nothing may start without a named login: Freehand's active
// connection is not Claude's, so it would go to another maker, perhaps to a
// paid key. It ends like any time in which a model answers nobody.
func (h Headless) Refused() error {
	if h.Connection != "" {
		return nil
	}
	path := filepath.Join(h.Home, "config.json")
	var active struct {
		Provider string
		Gateway  struct {
			Base string `json:"api_base"`
		}
	}
	err := readJSON(path, &active)
	if err == nil && (active.Provider != "claude" || active.Gateway.Base != "") {
		err = fmt.Errorf("the active connection in %s is not Claude's", path)
	}
	if err != nil {
		return &StartFailure{cause: fmt.Errorf(Unanswered+": nothing starts until Freehand's active connection is Claude's again: %w", err)}
	}
	return nil
}

// Start reports the actual session as soon as the CLI identifies it. A bad
// event stream permits no replacement while the process lives. Drain before waiting: a
// broken stdout pipe is not a cancellation protocol for surviving tools.
func (h Headless) Start(task string, log io.Writer, authorize func() error, attach func(project.Session) error) (Outcome, error) {
	args := []string{"--model", h.Model, "--effort", h.Effort, "-p", "-", "--json"}
	if h.Resume != nil {
		path := filepath.Join(h.Home, "sessions", h.Resume.ID)
		if _, err := h.identify(event{Type: "session", Path: path, ID: h.Resume.ID, Resumed: true}); err != nil {
			return Outcome{}, fmt.Errorf("cannot recall original Freehand session: %w", err)
		}
		var history struct{ Items []json.RawMessage }
		if err := readJSON(filepath.Join(path, "transcript.json"), &history); err != nil {
			return Outcome{}, err
		}
		if len(history.Items) == 0 {
			return Outcome{}, errors.New("empty Freehand session history")
		}
		args = append(args, "--resume", h.Resume.ID)
	} else if h.Connection != "" {
		args = append(args, "--connection", h.Connection)
	}
	cmd := exec.Command(h.Binary, args...)
	cmd.Dir = h.Directory
	// Freehand passes its environment on to tool shells. Start only with
	// the explicit work environment, never the launching client’s credentials.
	cmd.Env = append(h.Env, "FREEHAND_HOME="+h.Home)
	cmd.Stdin = strings.NewReader(task)
	cmd.Stderr = log
	if h.Held != nil {
		cmd.ExtraFiles = []*os.File{h.Held}
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Outcome{}, err
	}
	// Do all session and command preparation before the final Work decision.
	if err = authorize(); err != nil {
		pipe.Close()
		return Outcome{}, err
	}
	if err = cmd.Start(); err != nil {
		return Outcome{}, &StartFailure{cause: err}
	}
	out, readErr := h.observe(json.NewDecoder(pipe), attach)
	out.ProcessStarted = true
	_, drainErr := io.Copy(io.Discard, pipe)
	if failed := (*StartFailure)(nil); errors.As(readErr, &failed) {
		_ = cmd.Wait() // Its status only says that it refused.
		return Outcome{}, failed
	}
	return out, errors.Join(readErr, drainErr, cmd.Wait())
}

func (h Headless) observe(events *json.Decoder, attach func(project.Session) error) (Outcome, error) {
	var e event
	if err := events.Decode(&e); err != nil {
		return Outcome{}, fmt.Errorf("%w: %w", ErrNoSession, err)
	}
	if e.Type == "result" && e.Status == "error" && e.Session == "" {
		return Outcome{}, Refusal(e.Summary)
	}
	ref, err := h.identify(e)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Session: ref, Model: h.Model, Effort: h.Effort}
	if err = attach(ref); err != nil {
		return out, err
	}
	for {
		var raw json.RawMessage
		var next event
		err = events.Decode(&raw)
		if errors.Is(err, io.EOF) && out.Status != "" {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("incomplete headless result: %w", err)
		}
		var kind struct{ Type string }
		if err = json.Unmarshal(raw, &kind); err != nil {
			return out, fmt.Errorf("incomplete headless result: %w", err)
		}
		if kind.Type == "session" || out.Status != "" {
			return out, errors.New("ambiguous headless result")
		}
		if kind.Type != "result" {
			continue
		}
		if err = json.Unmarshal(raw, &next); err != nil {
			return out, fmt.Errorf("incomplete headless result: %w", err)
		}
		// Freehand names no model when it refuses the turn, as without a login.
		refused := next.Status == "error" && next.Model == ""
		if next.Session != e.Path || next.Model != h.Model && !refused {
			return out, errors.New("headless result mismatch")
		}
		out.Status, out.Summary, out.Usage = next.Status, next.Summary, next.Usage
	}
}
