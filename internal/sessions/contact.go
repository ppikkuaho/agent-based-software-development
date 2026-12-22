package sessions

import (
	"encoding/json"
	"errors"
	"strings"

	"gui2/internal/project"
)

// The transport is a stock Freehand follow-up, which uses the user channel.
// This envelope is created outside the body from the authenticated session,
// never parsed from prose. During assisted delivery the manager is the relay,
// not evidence that a planner or coordinator has its own active session.
type agentMessage struct {
	Origin           string
	SenderSession    string
	RecipientSession string
	ForRole          string
	Body             string
}

func Question(sender project.Session, topic, body string) (agentMessage, error) {
	var role string
	switch topic {
	case "order":
		role = "planner"
	case "operations":
		role = "coordinator"
	case "intent":
		role = "manager"
	default:
		return agentMessage{}, errors.New("question topic must be order, operations or intent")
	}
	if strings.TrimSpace(body) == "" {
		return agentMessage{}, errors.New("empty question")
	}
	return agentMessage{Origin: "agent", SenderSession: sender.ID, ForRole: role, Body: body}, nil
}

func (m agentMessage) To(recipient project.Session) (json.RawMessage, error) {
	m.RecipientSession = recipient.ID
	return json.Marshal(m)
}

// Reply includes the original question reference. Delivery of a reply is
// never a project authorization or user instruction.
func Reply(relay, recipient project.Session, ref any, body string) (string, error) {
	data, err := json.Marshal(struct {
		agentMessage
		ReplyTo any
	}{agentMessage{Origin: "agent", SenderSession: relay.ID, RecipientSession: recipient.ID, ForRole: "implementer", Body: body}, ref})
	return string(data), err
}
