package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const contactUsage = `gui2 contact ACTION WORKSPACE (during a locked turn)
  send   JSON: Key, Subject, Body, Job (original job ID or "manager").
         Manager: any attached job, or Ticket and Number instead of Job for an implementer.
         Architect and delegates: each other on the same comparison or the manager.
         Coordinator: manager. Returns the message ID, not proof it has been read.
  inbox  read pending messages addressed to this physical session
  reply  JSON: ID, Body. Only the addressed session can answer.
  sent   read your sent messages with any answers
No wake, launch or change in work. For a blocked implementation use dev ask and dev wait.`

func contact(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(contactUsage)
		return nil
	}
	if len(args) != 2 {
		return errors.New(contactUsage)
	}
	actor, err := sessions.Worker()
	if err != nil {
		actor, err = sessions.Current()
	}
	if err != nil {
		return err
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	enc := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "send":
		var req struct {
			work.Address
			Key, Subject, Body string
		}
		if err = input(&req); err != nil {
			return err
		}
		msg, err := sessions.Contact(actor, req.Subject, req.Body, 0)
		if err != nil {
			return err
		}
		id, err := s.Send(actor, req.Key, req.Address, msg.To)
		if err != nil {
			return err
		}
		return enc.Encode(struct{ ID int64 }{id})
	case "inbox", "sent":
		messages, err := s.Contacts(actor, args[0] == "sent")
		if err != nil {
			return err
		}
		return enc.Encode(messages)
	case "reply":
		var req struct {
			ID   int64
			Body string
		}
		if err = input(&req); err != nil {
			return err
		}
		msg, err := sessions.Contact(actor, "", req.Body, req.ID)
		if err != nil {
			return err
		}
		return s.AnswerContact(actor, req.ID, msg.To)
	default:
		return errors.New(contactUsage)
	}
}
