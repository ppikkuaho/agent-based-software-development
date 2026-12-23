package sessions

import (
	"encoding/json"
	"errors"
	"strings"

	"gui2/internal/project"
)

// The transport is a stock Freehand follow-up, which uses the user channel.
// agentMessage is the envelope of a formal later assignment to an original
// role. Its origin comes from the authenticated session, never from prose.
// Ordinary conversation uses Attributed.
type agentMessage struct {
	Origin           string
	SenderSession    string
	RecipientSession string
	Subject          string
	Body             string
}

func (m agentMessage) To(recipient project.Session) (json.RawMessage, error) {
	m.RecipientSession = recipient.ID
	return json.Marshal(m)
}

func Assignment(sender project.Session, body string) (agentMessage, error) {
	if strings.TrimSpace(body) == "" {
		return agentMessage{}, errors.New("empty assignment")
	}
	return agentMessage{Origin: "agent", SenderSession: sender.ID, Subject: "Assignment", Body: body}, nil
}
