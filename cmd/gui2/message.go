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
	var to string
	var reply int64
	switch {
	case args[0] == "peers" && (len(args) == 1 || len(args) == 2 && args[1] == "all"):
		peers, err := s.Peers(actor, len(args) == 2)
		return errors.Join(err, out.Encode(peers))
	case args[0] == "sent" && (len(args) == 1 || len(args) == 2 && args[1] == "all"):
		sent, err := s.Sent(actor)
		return errors.Join(err, out.Encode(firstLines(sent, len(args) == 2)))
	case len(args) == 2 && args[0] == "read":
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		m, err := s.Read(actor, id)
		if err != nil {
			return err
		}
		return out.Encode(m)
	case len(args) == 2 && args[0] == "send":
		to = args[1]
	case len(args) == 2 && args[0] == "reply":
		if reply, err = strconv.ParseInt(args[1], 10, 64); err != nil {
			return err
		}
	default:
		return errors.New(messageUsage)
	}
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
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
