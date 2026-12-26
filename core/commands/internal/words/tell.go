package words

import (
	"fmt"

	"core/agents"
	"core/storage"
)

var _ = textCommand("tell", always, "core tell AGENT|ROLE                           the message on stdin", inOneAct(tell))

func tell(a *storage.Act, p Parts, by caller, words []string, text string) (string, error) {
	if len(words) != 1 {
		return "", errForm
	}
	if err := needText(text); err != nil {
		return "", err
	}
	message := fmt.Sprintf("[Agent message from %s]\n%s%s", by.name, line(text), agents.EndOfMessage)
	agent := p.Agents.Tell(a, by.project, by.name, words[0], message)
	if agent == "" {
		return "", nobody(words[0])
	}
	p.Tracker.Asked(a, by.name)
	return agent, nil
}
