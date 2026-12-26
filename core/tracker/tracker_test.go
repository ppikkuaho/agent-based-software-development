package tracker_test

import (
	"fmt"
	"slices"
	"testing"

	"core/agents"
	"core/number"
	"core/storage"
	"core/tracker"
)

// told stands in for Agents: it knows one agent and remembers what it was told.
type told struct {
	agents.Door
	messages []string
}

func (x *told) Look(a *storage.Act, agent string) (agents.Report, bool) {
	return agents.Report{Project: "project of " + agent}, true
}

func (x *told) Tell(a *storage.Act, project, _, who, text string) string {
	x.messages = append(x.messages, project+"/"+who+": "+text)
	return who
}

// Whoever asked to be woken is told exactly once, also when the program is
// exchanged between any two steps. If a number is bad from the start he is refused
// at once, and never told.
func TestWakeBringsOneMessage(t *testing.T) {
	type news struct {
		of int // which of the three numbers
		is number.State
	}
	good, bad := number.State{Is: number.Good}, number.State{Is: number.Bad, Why: "exit 1"}
	const text = "project of builder-50/builder-50: the three have ended"
	for _, c := range []struct {
		name   string
		before number.State // of the first number, when Wake is called
		then   []news
		at     int // after how many news the message is there
		want   string
		err    string // of Wake
	}{
		{"all good", good, []news{{1, number.State{}}, {1, good}, {2, good}, {0, good}, {2, good}}, 3, text, ""},
		{"one turns bad", good, []news{{1, bad}, {2, bad}, {1, bad}}, 1, text + "\n\n2: exit 1", ""},
		{"one was bad", bad, []news{{1, good}, {2, good}, {0, bad}}, 0, "", "1 is bad (exit 1)"},
	} {
		for _, restart := range []bool{false, true} {
			name := c.name
			if restart {
				name += ", with restarts"
			}
			t.Run(name, func(t *testing.T) {
				folder, x := t.TempDir(), &told{}
				states := map[number.N]number.State{}
				look := func(a *storage.Act, n number.N) (number.State, bool) {
					state, ok := states[n]
					return state, ok
				}
				var s *storage.Store
				var d tracker.Door
				step := func(do func(a *storage.Act)) {
					t.Helper()
					if err := s.Act(func(a *storage.Act) error { do(a); return nil }); err != nil {
						t.Fatal(err)
					}
				}
				open := func() {
					t.Helper()
					var err error
					if s, err = storage.Open(folder); err != nil {
						t.Fatal(err)
					}
					d = tracker.New(s, x, nil, look, nil,
						func(*storage.Act, number.N) (tracker.Change, bool) { return tracker.Change{}, false })
					step(d.Start)
				}
				open()
				defer func() { s.Close() }()

				var numbers []number.N
				step(func(a *storage.Act) {
					for range 3 {
						n := a.Number()
						numbers, states[n] = append(numbers, n), number.State{}
					}
					states[numbers[0]] = c.before
				})
				err := s.Act(func(a *storage.Act) error {
					return d.Wake(a, "builder-50", "the three have ended", tracker.After{Numbers: numbers})
				})
				if (err != nil || c.err != "") && fmt.Sprint(err) != c.err {
					t.Fatalf("Wake gave %v, not %q", err, c.err)
				}
				for i := 0; ; i++ {
					var want []string
					if i >= c.at && c.err == "" {
						want = []string{c.want}
					}
					if !slices.Equal(x.messages, want) {
						t.Fatalf("after %d news the agent was told %q, not %q", i, x.messages, want)
					}
					if i == len(c.then) {
						return
					}
					if restart {
						s.Close()
						open()
					}
					n := numbers[c.then[i].of]
					states[n] = c.then[i].is
					step(func(a *storage.Act) { d.Changed(a, n) })
				}
			})
		}
	}
}
