package figures

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/sessions"
)

// Protects: messages are made rarer by this figure. A turn that did something
// and is counted as without a result, or the other way round, looks like any other.
func TestWakes(t *testing.T) {
	const (
		plan   = "A plan was recorded: 1a, the first for its design. Read it."
		orders = "3 more orders are wanted from you. 0 are ready, for 3 slots."
		before = "3 more orders are wanted. 0 are ready, for 3 slots." // the words until December 2026, which the records keep
	)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tick := func() time.Time { now = now.Add(time.Minute); return now }
	records := map[string][]time.Time{}
	// "record: x" is a command x during which the manager records something.
	turn := func(from, text string, commands ...string) []sessions.Event {
		list := []sessions.Event{{Kind: sessions.TurnBegan, At: tick(), Text: "[" + from + ", not from an agent or the user · message 1]\n" + text}}
		for _, c := range commands {
			c, recorded := strings.CutPrefix(c, "record: ")
			if recorded {
				records["m"] = append(records["m"], tick())
			}
			c, failed := strings.CutPrefix(c, "failed: ")
			list = append(list, sessions.Event{Kind: sessions.Ran, At: tick(), Text: c, Failed: failed})
		}
		return append(list, sessions.Event{Kind: sessions.TurnEnded, At: tick()})
	}
	const gui2 = "Message from GUI 2"
	f := facts{records: records, lost: []string{"the calls of 1 conversations: its journal is gone"}, heard: []heard{
		{role: "manager", session: "m", events: slices.Concat(
			turn(gui2, plan, "gui2 plan read . 1a | head"),
			turn(gui2, plan, "record: python3 decide.py"),
			turn(gui2, plan, "save_steering"),
			turn(gui2, plan),
			turn("Agent message from planner", plan), // no message of GUI 2 itself
			turn(gui2, "Something new.", "failed: git commit -m x"),
			[]sessions.Event{{Kind: sessions.TurnBegan}, {Kind: sessions.TurnEnded}}, // no message at all
			turn(gui2, plan)[:1],                                                     // its process was killed, as another turn follows
			turn(gui2, plan)[:1])},
		{role: "planner", session: "p", events: slices.Concat(
			turn(gui2, before, "cd /a && git -C b commit -qm x"),
			turn(gui2, orders, "gui2 plan exhausted . <<'E'\nAll wait.\nE"),
			turn(gui2, orders, "git -c user.name='A B' commit -qm y"))},
	}}
	r := wakes(f)
	want := []string{"all: 56% (cases: 9)", "manager: 67% (cases: 6)", "planner: (cases: 3)",
		"A plan was recorded: 60% (cases: 5)", "… more orders are wanted: (cases: 3)", "other: (cases: 1)"}
	if got := r.Values(nil); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	missing := strings.Join(r.Missing, "\n")
	for _, m := range []string{"its journal is gone", "rightly do nothing", "the outcome of 1 turns"} {
		if !strings.Contains(missing, m) {
			t.Errorf("%q is not in %q", m, missing)
		}
	}

	for command, want := range map[string]bool{
		"save_steering":                      true,
		"cd a; git add . && git commit -m x": true,
		"if x; then git commit; fi":          true,
		"echo save_steering":                 false,
		"git log; git show commit":           false,
		"gui2 message send planner":          false, // Work knows whether it was sent.
	} {
		if unrecorded.MatchString(command) != want {
			t.Errorf("%q: %t", command, !want)
		}
	}

	// A notice that is worded anew would quietly become "other".
	source, err := os.ReadFile("../execution/notices.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notices {
		for _, part := range strings.Split(n, "…") {
			if !strings.Contains(string(source), part) {
				t.Errorf("notices.go does not say %q", part)
			}
		}
	}
	if got := notice("[Message from GUI 2]\ncode-review:direct:a reported 2 findings. Read them."); got != "… reported … findings" {
		t.Error(got)
	}
}
