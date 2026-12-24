package figures

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gui2/internal/sessions"
)

func init() { add(9, wakes) }

// turn is a row for each time that an agent was given a turn.
type turn struct {
	began  string // the message that began it, empty if none did
	result bool   // it changed the records, sent a message or committed
	ended  bool
}

func turns(events []sessions.Event) (list []turn) {
	for _, e := range events {
		if e.Kind == sessions.TurnBegan {
			if len(list) > 0 {
				list[len(list)-1].ended = true // also if its process was killed
			}
			list = append(list, turn{began: e.Text})
		}
		if len(list) == 0 {
			continue
		}
		t := &list[len(list)-1]
		t.ended = t.ended || e.Kind == sessions.TurnEnded
		t.result = t.result || e.Kind == sessions.Ran && !e.Failed && writes(e.Text)
	}
	return list
}

var (
	document = regexp.MustCompile(`(?:^|[^<])<<-?\s*['"]?(\w+)`)
	quoted   = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)
	// Only where a command can stand, and by its bare name: another path is a
	// build that is tried out, with records of its own.
	writing = regexp.MustCompile(`(?:^|[\n;&|({]|\b(?:then|do|else)\s)\s*(?:` +
		`dev\s+(?:submit|wait)|` +
		`gui2\s+(?:message\s+(?:send|reply)|` +
		`plan\s+(?:record|detail|exhausted|reassign|withdraw|takeback)|` +
		`review\s+(?:request|record|decide|fix|recheck)|` +
		`architecture\s+(?:offer|review|delegate)|design\s+(?:offer|review)|` +
		`production\s+(?:assignment|begin|change|allowance)|prepared\s+(?:pause|resume)|` +
		`assess|first|submit|merge|long|continue|establish)|` +
		`git\s+(?:-[cC]\s+\S+\s+)*commit)(?:$|[\s;&|)])[^\n;&|]*`)
)

// writes tells whether a command changes the records, sends a message or
// commits. What a text or a script in it says is no command.
func writes(command string) bool {
	if command == "save_steering" {
		return true
	}
	var lines []string
	end := ""
	for _, line := range strings.SplitAfter(command, "\n") {
		if end != "" {
			if strings.TrimSpace(line) == end {
				end = ""
			}
			continue
		}
		if m := document.FindStringSubmatch(line); m != nil {
			end = m[1]
		}
		lines = append(lines, line)
	}
	text := strings.ReplaceAll(strings.Join(lines, ""), "\\\n", " ")
	return slices.ContainsFunc(writing.FindAllString(quoted.ReplaceAllString(text, "_"), -1), func(c string) bool {
		return !strings.Contains(c, "--help")
	})
}

// notices are the kinds of message, in the words of execution/notices.go. The
// dots stand for what differs.
var notices = []string{
	"The fix for one of your findings is on main",
	"The manager returned",
	"Design … was released for planning",
	"An architecture was handed in",
	"A design for … was handed in",
	"A plan was recorded",
	"Everything planned for stage … is on main",
	"The coordinator accepted stage",
	"Orders are ready, but no implementer may start",
	"The coordinator referred finding",
	"The manager decided that finding … is to be corrected",
	"The reviewer checked the fix",
	"Ticket … was taken from you",
	"You stopped, and ticket … is still assigned to you",
	"You stopped, and your assignment is still open",
	"Your process was stopped",
	"The agent on … stopped again",
	"Still assigned",
	"The long test … failed",
	"Version … could not start an agent",
	"The last ten merges took",
	"No second copy of the code and the records",
	"Main at … does not pass",
	"This is unfinished and nobody is working on it",
	"… more orders are wanted",
	"… reported … findings",
	"… could not be started",
}

// notice is the kind of a message of GUI 2, or empty if it is of somebody else.
func notice(message string) string {
	head, text, _ := strings.Cut(message, "\n")
	if !strings.HasPrefix(head, "[Message from GUI 2") {
		return ""
	}
	first, _, _ := strings.Cut(text, "\n")
	first, _, _ = strings.Cut(first, ". ")
	for _, n := range notices {
		start, others, _ := strings.Cut(n, "…")
		rest, is := strings.CutPrefix(first, start)
		for _, part := range strings.Split(others, "…") {
			_, after, found := strings.Cut(rest, part)
			rest, is = after, is && found
		}
		if is {
			return n
		}
	}
	return "other"
}

func wakes(f facts) Figure {
	r := Figure{Name: "Wakes without a result",
		Definition: "Turns that a message of GUI 2 began and in which the agent changed nothing in the records, sent no message and committed nothing. By role and by kind of message."}
	var whole []row
	roles, kinds := map[string][]row{}, map[string][]row{}
	open := 0
	for _, h := range f.heard {
		for _, t := range turns(h.events) {
			kind := notice(t.began)
			if kind == "" {
				continue
			}
			if !t.ended {
				open++
				continue
			}
			var w row
			if !t.result {
				w.value = 1
			}
			whole, roles[h.role], kinds[kind] = append(whole, w), append(roles[h.role], w), append(kinds[kind], w)
		}
	}
	r.values = []value{{"all", whole, share}}
	for _, of := range []map[string][]row{roles, kinds} {
		var part []value
		for name, rows := range of {
			part = append(part, value{name, rows, share})
		}
		slices.SortFunc(part, func(a, b value) int {
			if n := len(b.rows) - len(a.rows); n != 0 {
				return n
			}
			return strings.Compare(a.name, b.name)
		})
		r.values = append(r.values, part...)
	}
	r.Missing = append(slices.Clone(f.lost),
		"whether the wake was in vain: an agent can read, think and rightly do nothing",
		"what a script of the agent did, and how a command ended if others followed it in the same call: the last one counts")
	if open > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("the outcome of %d turns that have not ended", open))
	}
	return r
}
