package words

import (
	"fmt"
	"time"

	"core/agents"
	"core/storage"
	"core/tracker"
)

var _ = textCommand("tell", always, "core tell AGENT|ROLE                           the message on stdin", inOneAct(tell))

func tell(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) != 1 {
		return "", errForm
	}
	if err := needText(text); err != nil {
		return "", err
	}
	message := fmt.Sprintf("[Agent message from %s]\n%s\n%s", by.name, text, agents.EndOfMessage)
	began := time.Now()
	agent := p.Agents.Tell(a, by.project, by.name, words[0], message, "")
	if agent == "" {
		return "", tracker.Nobody(words[0])
	}
	p.Tracker.Asked(a, by.name)
	if now, _ := p.Agents.Look(a, agent); !now.Since.Before(began) { // a message alone does not change since when one is at rest or at work
		return agent + "\nThis agent is new and has no order, only your message. An order goes with core open.", nil
	}
	return agent, nil
}
