package sessions

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"gui2/internal/project"
)

// Journal is what happened in a conversation, in order.
type Journal struct {
	Events     []Event
	Unreadable int // lines that may have been any event
	// Typed has the time of each text that came neither from an agent nor from
	// GUI 2 as a message. For an agent that GUI 2 starts, its order is one.
	Typed []time.Time
}

type EventKind string

const (
	Called EventKind = "call" // the model answered
	// Refreshed: Freehand kept the cache alive during a long command. This uses
	// tokens and is no call of the agent.
	Refreshed EventKind = "refresh"
	Compacted EventKind = "compaction" // comes after the calls that wrote the summary
	Shortened EventKind = "shortening" // the context was made shorter by an edit during a turn, so by the agent
	TurnBegan EventKind = "turn began"
	// TurnEnded is missing if the journal does not say it: the process was
	// killed, or a turn in a terminal stopped at a limit.
	TurnEnded EventKind = "turn ended"
	// Ran: a command or another tool of the agent has ended.
	Ran EventKind = "command"
)

type Event struct {
	Kind   EventKind
	At     time.Time // of a call: when the answer was there. Zero if not known
	Call   *Call     // of Called and Refreshed
	Failed bool      // of TurnEnded: with an error. Of Ran: with another exit code than 0
	Text   string    // of TurnBegan: the message that began it, if one did. Of Ran: the command, or the name of the other tool
}

type Call struct {
	Sent       time.Time // zero if not known, as for a refresh
	Model      string    // empty if not known, as for a refresh
	Compaction bool
	Tokens     *Tokens // nil if the service did not report them
}

// Tokens of one call. Input includes Cached and Written.
type Tokens struct {
	Input, Cached, Output int64
	Written               *int64  // nil if not known
	Apart                 *Writes // nil if not known
}

// Writes are the parts of Written, by how long the cache keeps them. They have
// different prices.
type Writes struct {
	FiveMinutes, Hour int64
}

// ErrNoAnswer means that the conversation has begun and no turn of it has ended
// yet, nor has the model answered. So nothing is missing.
var ErrNoAnswer = errors.New("no answer yet")

// ReadJournal only reads, also while the conversation goes on: a last line that
// is still being written is left out. Freehand journals no answer that broke off.
func ReadJournal(ref project.Session) (Journal, error) {
	var r reader
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
	f, err := os.Open(filepath.Join(dir, "log", "journal.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Stat(dir); e != nil {
			return r.Journal, errors.New("the conversation is gone")
		}
		var meta struct{ Status string }
		if e := readJSON(filepath.Join(dir, ".state", "meta.json"), &meta); errors.Is(e, os.ErrNotExist) || e == nil && meta.Status == "" {
			return r.Journal, ErrNoAnswer
		}
		return r.Journal, errors.New("its journal is gone")
	}
	if err != nil {
		return r.Journal, fmt.Errorf("its journal cannot be read: %w", err)
	}
	defer f.Close()
	lines := bufio.NewReader(f)
	for {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			r.endReplied()
			return r.Journal, nil
		}
		if err != nil {
			return r.Journal, fmt.Errorf("its journal cannot be read: %w", err)
		}
		r.add(line)
	}
}

// reader finds the turns, which Freehand marks only in part.
type reader struct {
	Journal
	inTurn  bool
	cutOff  bool   // the last answer was, so another call follows
	replied *Event // the end of the turn, unless a command follows the text
	command string // the one that runs; of several at once Freehand runs only the last
}

func (r *reader) event(e Event) {
	switch e.Kind {
	case TurnBegan:
		r.inTurn = true
	case TurnEnded:
		r.inTurn, r.replied = false, nil
	}
	r.Events = append(r.Events, e)
}

func (r *reader) endReplied() {
	if r.replied != nil {
		r.event(*r.replied)
	}
}

func (r *reader) add(line []byte) {
	var e struct {
		TS          float64
		Kind        string
		Status      any     // a word, or the number of an HTTP answer
		Queued      bool    // taken during a turn, or at the start of one without a terminal
		ContextOnly bool    `json:"context_only"` // shared without asking for a turn
		Images      *int    // missing in what GUI 2 itself adds
		Steered     bool    // typed, and taken during an answer
		When        string  // an edit was loaded
		Before      *int64  `json:"tokens_before"`
		After       *int64  `json:"tokens_after_est"`
		OK          *bool   // of a refresh
		Latency     float64 `json:"latency_s"`
		Model       string
		Purpose     string
		Input       int64  `json:"input_tokens"`
		Cached      int64  `json:"cached_tokens"`
		Written     *int64 `json:"cache_write_tokens"`
		FiveMinutes *int64 `json:"cache_write_5m_tokens"`
		Hour        *int64 `json:"cache_write_1h_tokens"`
		Output      int64  `json:"output_tokens"`
		Text        string
		Tool        string
		Args        string // JSON
		ExitCode    int    `json:"exit_code"`
	}
	if json.Unmarshal(line, &e) != nil {
		r.Unreadable++
		return
	}
	var at, sent time.Time
	if e.TS != 0 {
		at = time.UnixMilli(int64(math.Round(e.TS * 1000)))
		if e.Latency != 0 {
			sent = at.Add(-time.Duration(e.Latency * float64(time.Second)))
		}
	}
	switch e.Kind {
	case "tool_call":
		r.replied = nil
	case "input_transformations", "finish", "turn_end", "interrupt": // belong to the reply before them
	default:
		r.endReplied()
	}
	switch e.Kind {
	case "user":
		if !e.ContextOnly && (e.Images != nil || e.Steered) && !isMessage(e.Text) {
			r.Typed = append(r.Typed, at)
		}
		if !e.ContextOnly && (!e.Queued || !r.inTurn) {
			r.event(Event{Kind: TurnBegan, At: at, Text: e.Text})
		}
	case "model_call", "cache_keepalive":
		if e.OK != nil && !*e.OK { // a refresh that failed has no usage
			return
		}
		c := &Call{Sent: sent, Model: e.Model, Compaction: e.Purpose == "compaction"}
		if e.Input != 0 { // 0 is Freehand's word for a missing report: every request has input
			c.Tokens = &Tokens{Input: e.Input, Cached: e.Cached, Written: e.Written, Output: e.Output}
			if e.FiveMinutes != nil && e.Hour != nil {
				c.Tokens.Apart = &Writes{FiveMinutes: *e.FiveMinutes, Hour: *e.Hour}
			}
		}
		if e.Kind == "cache_keepalive" {
			r.event(Event{Kind: Refreshed, At: at, Call: c})
			return
		}
		if !r.inTurn { // without a terminal, a turn can begin without a message
			r.event(Event{Kind: TurnBegan, At: sent})
		}
		r.cutOff = e.Status == "incomplete"
		r.event(Event{Kind: Called, At: at, Call: c})
	case "compaction":
		r.event(Event{Kind: Compacted, At: at})
	case "transcript_edit":
		if e.When == "mid-turn" && e.Before != nil && e.After != nil && *e.After < *e.Before {
			r.event(Event{Kind: Shortened, At: at})
		}
	case "assistant":
		if !r.cutOff {
			r.replied = &Event{Kind: TurnEnded, At: at}
		}
	case "finish", "turn_end":
		r.event(Event{Kind: TurnEnded, At: at, Failed: e.Status == "error" || e.Status == "stopped_unanswered"})
	case "tool_call":
		r.command = e.Tool
		var args struct{ Command string }
		if e.Tool == "bash" && json.Unmarshal([]byte(e.Args), &args) == nil {
			r.command = args.Command
		}
	case "tool_result":
		r.event(Event{Kind: Ran, At: at, Failed: e.ExitCode != 0, Text: r.command})
	case "interrupt": // also of a turn that was stopped before it began
		if r.inTurn {
			r.event(Event{Kind: TurnEnded, At: at})
		}
	}
}
