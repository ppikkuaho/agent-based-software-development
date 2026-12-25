package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const messageUsage = `gui2 message send RECIPIENT    put the text on stdin into that conversation
gui2 message reply MESSAGE     the same, to whoever sent you that message
gui2 message sent [all]        your last 20 messages, or all: number, to whom, when,
                               if taken or why not, first line (… after 100 characters)
gui2 message read MESSAGE      one message whole, if you sent or received it
gui2 message peers [all]       who is on the project, by role or session; only with
                               all also those whose ticket, design or review is
                               done or withdrawn. You can write to them either way
From the implementer of a ticket, send planner reaches the planner of that ticket,
or whoever wrote its order if it has no design. From anybody else it reaches the
planner that every project has; the planner of one design has a name of its own in
peers and gui2 plan show.
The recipient reads it like typed input, marked as coming from you. It asks for
no answer and grants nothing. The command returns once the message is saved.
A worker that cannot go on without the answer can then use dev wait.`

const noMessageCall = `NOTHING WAS DONE: that is no call of gui2 message. The calls are: send RECIPIENT and reply MESSAGE, with the text on stdin; read MESSAGE; sent [all]; peers [all]. gui2 message --help explains them.`

// notSent is for a wrong send or reply. Small models took the whole help for
// success and waited for an answer.
func notSent(action, to string) error {
	if to == "" || strings.ContainsFunc(to, unicode.IsSpace) {
		to = map[string]string{"send": "RECIPIENT", "reply": "MESSAGE"}[action]
	}
	return fmt.Errorf(`NOTHING WAS SENT: the text has to come on stdin, not behind the recipient. This form works:
gui2 message %s %s <<'EOF'
your text
EOF
Send it again before you wait for an answer.`, action, to)
}

// conversation is this Freehand session, by its locked turn, and its project.
// An interactive session has none until the user establishes one.
func conversation() (project.Session, *project.Project, error) {
	actor, err := sessions.Current()
	if err == nil {
		p, err := project.ForManager(actor)
		return actor, p, err
	}
	if actor, err = sessions.Worker(); err != nil {
		return actor, nil, err
	}
	p, err := project.Open(os.Getenv("GUI2_PROJECT"))
	return actor, &p, err
}

func message(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(messageUsage)
		return nil
	}
	// Before anything is opened or read: stdin may never end.
	var to string
	var reply int64
	switch all := len(args) == 1 || len(args) == 2 && args[1] == "all"; {
	case args[0] == "send" || args[0] == "reply":
		if len(args) > 1 {
			to = args[1]
		}
		if args[0] == "reply" {
			var err error
			if reply, err = strconv.ParseInt(to, 10, 64); err != nil {
				to = ""
			}
		}
		if len(args) != 2 || to == "" {
			return notSent(args[0], to)
		}
	case args[0] == "read" && len(args) == 2, (args[0] == "sent" || args[0] == "peers") && all:
	default:
		return errors.New(noMessageCall)
	}
	actor, p, err := conversation()
	if err != nil {
		return err
	}
	if p == nil {
		return work.ErrAuthority
	}
	s, err := work.Open(*p)
	if err != nil {
		return err
	}
	defer s.Close()
	out := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "peers":
		peers, err := s.Peers(actor, len(args) == 2)
		return errors.Join(err, out.Encode(peers))
	case "sent":
		sent, err := s.Sent(actor)
		return errors.Join(err, out.Encode(firstLines(sent, len(args) == 2)))
	case "read":
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		m, err := s.Read(actor, id)
		if err != nil {
			return err
		}
		return out.Encode(m)
	}
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(text)) == "" {
		return notSent(args[0], to)
	}
	if args[0] == "reply" {
		to = "" // the number names the recipient
	}
	m, err := s.Send(actor, to, reply, string(text))
	if err != nil {
		return err
	}
	execution.Notify(*p, s, m.Recipient())
	return out.Encode(struct{ Message int64 }{m.ID})
}

type sentLine struct {
	Message           int64
	To, Sent          string
	Accepted, Problem string `json:",omitempty"`
	FirstLine         string
}

// firstLines is enough to find a message. gui2 message read gives the rest.
func firstLines(sent []work.Message, all bool) []sentLine {
	if !all {
		sent = sent[max(0, len(sent)-20):]
	}
	lines := []sentLine{}
	for _, m := range sent {
		first, _, _ := strings.Cut(strings.TrimSpace(m.Text), "\n")
		if r := []rune(first); len(r) > 100 {
			first = string(r[:100]) + "…"
		}
		lines = append(lines, sentLine{m.ID, m.To, m.Sent, m.Accepted, m.Problem, first})
	}
	return lines
}

// sessionInput is the private bridge for a Freehand turn. It records what
// this conversation has saved and returns what it has not, as far as pending
// gives it: a running turn gets more than a window that would begin one.
func sessionInput(record func(*work.Store, project.Session, []int64) error, pending func(*work.Store, project.Session) ([]work.Message, error)) error {
	var ids []int64
	if err := input(&ids); err != nil {
		return err
	}
	type message struct {
		ID   int64
		Text string
	}
	inputs := []message{}
	out := json.NewEncoder(os.Stdout)
	actor, p, err := conversation()
	if err != nil {
		return err
	}
	if p == nil {
		return out.Encode(inputs)
	}
	// Talking about a project must not create its production records.
	dir, err := p.ExistingOperations()
	if err == nil {
		_, err = os.Stat(filepath.Join(dir, "work.sqlite"))
	}
	if errors.Is(err, os.ErrNotExist) {
		return out.Encode(inputs)
	}
	if err != nil {
		return err
	}
	s, err := work.Open(*p)
	if err != nil {
		return err
	}
	defer s.Close()
	if err = record(s, actor, ids); err != nil {
		return err
	}
	held, err := pending(s, actor)
	if err != nil {
		return err
	}
	for _, m := range held {
		inputs = append(inputs, message{m.ID, sessions.Attributed(m.From, m.ID, m.ReplyTo, m.Text)})
	}
	return out.Encode(inputs)
}
