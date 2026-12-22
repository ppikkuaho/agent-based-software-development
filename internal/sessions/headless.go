package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"gui2/internal/project"
)

// Headless uses stock Freehand's JSON events. No screen scraping, session
// discovery by recency, synthetic trust or changes to shared settings.
type Headless struct {
	Binary, Home, Directory, Model, Effort string
	Env                                    []string
	Resume                                 *project.Session
}

type Outcome struct {
	Session                        project.Session
	Model, Effort, Status, Summary string
	Usage                          json.RawMessage
}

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
		return project.Session{}, errors.New("wrong original implementer session")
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
		Model, Workdir string
		Effort         string `json:"reasoning_effort"`
	}
	if err = readJSON(filepath.Join(path, "config.json"), &cfg); err != nil {
		return project.Session{}, err
	}
	if meta.ID != e.ID || meta.Interactive == nil || *meta.Interactive || meta.Cwd != h.Directory || cfg.Workdir != h.Directory || cfg.Model != h.Model || cfg.Effort != h.Effort {
		return project.Session{}, fmt.Errorf("headless session mismatch: %s, %s, %s, %s", meta.ID, cfg.Workdir, cfg.Model, cfg.Effort)
	}
	return project.Session{Home: h.Home, ID: e.ID}, nil
}

// Start reports the actual session as soon as the CLI identifies it. A bad
// event stream never permits a replacement launch. Drain before waiting: a
// broken stdout pipe is not a cancellation protocol for surviving tools.
func (h Headless) Start(task string, log io.Writer, authorize func() error, attach func(project.Session) error) (Outcome, error) {
	args := []string{"--model", h.Model, "--effort", h.Effort, "-p", "-", "--json"}
	if h.Resume != nil {
		path := filepath.Join(h.Home, "sessions", h.Resume.ID)
		if _, err := h.identify(event{Type: "session", Path: path, ID: h.Resume.ID, Resumed: true}); err != nil {
			return Outcome{}, fmt.Errorf("cannot recall original implementer: %w", err)
		}
		var history struct{ Items []json.RawMessage }
		if err := readJSON(filepath.Join(path, "transcript.json"), &history); err != nil {
			return Outcome{}, err
		}
		if len(history.Items) == 0 {
			return Outcome{}, errors.New("empty implementer history")
		}
		args = append(args, "--resume", h.Resume.ID)
	}
	cmd := exec.Command(h.Binary, args...)
	cmd.Dir = h.Directory
	// Freehand passes its environment on to tool shells. Start only with
	// the explicit work environment, never the launching client’s credentials.
	cmd.Env = append(h.Env, "FREEHAND_HOME="+h.Home)
	cmd.Stdin = strings.NewReader(task)
	cmd.Stderr = log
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
		return Outcome{}, err
	}
	out, readErr := h.observe(json.NewDecoder(pipe), attach)
	_, drainErr := io.Copy(io.Discard, pipe)
	return out, errors.Join(readErr, drainErr, cmd.Wait())
}

func (h Headless) observe(events *json.Decoder, attach func(project.Session) error) (Outcome, error) {
	var e event
	if err := events.Decode(&e); err != nil {
		return Outcome{}, fmt.Errorf("no session event: %w", err)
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
		var next event
		err = events.Decode(&next)
		if errors.Is(err, io.EOF) && out.Status != "" {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("incomplete headless result: %w", err)
		}
		if next.Type == "session" || out.Status != "" {
			return out, errors.New("ambiguous headless result")
		}
		if next.Type != "result" {
			continue
		}
		if next.Session != e.Path || next.Model != h.Model {
			return out, errors.New("headless result mismatch")
		}
		out.Status, out.Summary, out.Usage = next.Status, next.Summary, next.Usage
	}
}

// SignedOut compares the final reply with the expected receipt. A particular
// blocker is for the responsible role to assess, not inferred from exit zero.
func SignedOut(out Outcome, expected any) bool {
	if out.Status != "done" && out.Status != "replied" {
		return false
	}
	data, err := json.Marshal(expected)
	if err != nil {
		return false
	}
	reply := strings.TrimSpace(out.Summary)
	// dev submit prints one JSON line. A report may precede that line,
	// but never search backward past a later statement or strip a quote.
	last := reply[strings.LastIndexByte(reply, '\n')+1:]
	if strings.HasPrefix(last, "{") {
		reply = last
	}
	if strings.HasPrefix(reply, "{") {
		var got, want any
		return json.Unmarshal(data, &want) == nil && json.Unmarshal([]byte(reply), &got) == nil && reflect.DeepEqual(got, want)
	}
	return finalReceipt(reply, data)
}

// The implementer can end a report with a formatted receipt rather than
// echoing the whole submission JSON. Compare a complete final block, not
// tokens found somewhere in the discussion or in a quoted tool response.
func finalReceipt(reply string, data []byte) bool {
	var r struct {
		Ticket, Revision, Run, Submitted string
		Number                           int
		Report                           struct{ OpenIssues string }
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Number < 1 {
		return false
	}
	for _, field := range []string{r.Ticket, r.Revision, r.Run, r.Submitted} {
		if field == "" || strings.ContainsAny(field, "`\r\n") {
			return false
		}
	}
	const heading = "**Submission receipt**\n"
	before, body, found := strings.Cut(strings.ReplaceAll(reply, "\r\n", "\n"), heading)
	if !found || (before != "" && !strings.HasSuffix(before, "\n\n")) {
		return false
	}
	want := fmt.Sprintf("- Ticket: `%s` #%d\n- Commit: `%s`\n- Check: `%s`\n- Submitted: `%s`",
		r.Ticket, r.Number, r.Revision, r.Run, r.Submitted)
	return body == want || (r.Report.OpenIssues != "" && !strings.ContainsAny(r.Report.OpenIssues, "\r\n") &&
		body == want+"\n- Open issues: "+r.Report.OpenIssues)
}
