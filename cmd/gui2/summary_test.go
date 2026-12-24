package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: an unknown value is never a 0 or a made-up date. Whoever reads the
// output would take it for a fact. The tests of the readers do not see how
// their gaps are printed, and a new field without its tag breaks nothing else.
func TestWhatIsNotKnownIsNotZero(t *testing.T) {
	home := t.TempDir()
	journal := func(id, text string) work.Conversation {
		dir := filepath.Join(home, "sessions", id, "log")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return work.Conversation{Session: &project.Session{Home: home, ID: id}}
	}
	for name, c := range map[string]work.Conversation{
		"not confirmed": {},
		"gone":          {Session: &project.Session{Home: home, ID: "gone"}},
		"not reported":  journal("a", `{"kind":"model_call","input_tokens":0,"output_tokens":0}`+"\n"),
		"unreadable":    journal("b", "{\n"),
	} {
		if m := measured(c); m.Usage != nil || m.Missing == "" {
			t.Errorf("%s: %+v, %q", name, m.Usage, m.Missing)
		}
	}
	if m := measured(journal("c", `{"kind":"model_call","input_tokens":7,"output_tokens":2}`+"\n")); m.Usage == nil || m.Usage.Input != 7 || m.Missing != "" {
		t.Errorf("known usage: %+v, %q", m.Usage, m.Missing)
	}

	// One of everything that has times, and none of them is known.
	text, err := json.Marshal(figures{
		History: work.History{
			Designs:   []work.Step{{}},
			Decisions: []work.DesignDecision{{}},
			Stages:    []work.StageHistory{{}},
			Tickets:   []work.TicketHistory{{Attempts: []work.AttemptHistory{{}}, Questions: []work.Question{{}}}},
			Reviews:   []work.ReviewHistory{{}},
			Findings:  []work.FindingHistory{{}},
			Rechecks:  []work.RecheckHistory{{}},
		},
		Conversations: []spent{{}},
		Checks:        []development.Ran{{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "0001-01-01") || strings.Contains(string(text), `"Findings":0`) {
		t.Errorf("an unknown value is printed: %s", text)
	}
}
