package figures

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gui2/internal/sessions"
)

// Protects: messages are made rarer by this figure. A turn that did something
// and is counted as without a result, or the other way round, looks like any other.
func TestWakes(t *testing.T) {
	const (
		plan   = "A plan was recorded: 1a, the first for its design. Read it."
		orders = "3 more orders are wanted. 0 are ready, for 3 slots."
	)
	turn := func(from, text string, commands ...string) []sessions.Event {
		list := []sessions.Event{{Kind: sessions.TurnBegan, Text: "[" + from + ", not from an agent or the user · message 1]\n" + text}}
		for _, c := range commands {
			c, failed := strings.CutPrefix(c, "failed: ")
			list = append(list, sessions.Event{Kind: sessions.Ran, Text: c, Failed: failed})
		}
		return append(list, sessions.Event{Kind: sessions.TurnEnded})
	}
	const gui2 = "Message from GUI 2"
	f := facts{lost: []string{"the calls of 1 conversations: its journal is gone"}, heard: []heard{
		{role: "manager", events: slices.Concat(
			turn(gui2, plan, "gui2 plan read . 1a | head"),
			turn(gui2, plan, "gui2 message send planner <<'E'\nGood.\nE"),
			turn(gui2, plan, "save_steering"),
			turn(gui2, plan),
			turn("Agent message from planner", plan), // no message of GUI 2 itself
			turn(gui2, "Something new.", "failed: gui2 assess ."),
			[]sessions.Event{{Kind: sessions.TurnBegan}, {Kind: sessions.TurnEnded}}, // no message at all
			turn(gui2, plan)[:1],                                                     // its process was killed, as another turn follows
			turn(gui2, plan)[:1])},
		{role: "planner", events: slices.Concat(
			turn(gui2, orders, "cd /a && git -C b commit -qm x"),
			turn(gui2, orders, "cat > a <<E\ngui2 plan detail .\nE\ngui2 plan detail --help"))},
	}}
	r := wakes(f)
	want := []string{"all: 62% (cases: 8)", "manager: 67% (cases: 6)", "planner: (cases: 2)",
		"A plan was recorded: 60% (cases: 5)", "… more orders are wanted: (cases: 2)", "other: (cases: 1)"}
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
		"x=1; dev submit < report.json":                   true,
		"python3 r.py | gui2 review record /a; echo $?":   true,
		"(gui2 plan \\\n exhausted . < a)":                true,
		"echo 'then; gui2 message send manager'":          false,
		"python3 - <<'E'\nrun('''\ngit commit''')\nE\nls": false,
		"$T/build/gui2 plan record .":                     false,
		"HOME=/tmp/a gui2 plan record .":                  false,
		"gui2 review show .; git log; dev run -- ls":      false,
		"grep -n gui2 submit":                             false,
	} {
		if writes(command) != want {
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
