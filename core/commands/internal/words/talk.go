package words

import (
	"errors"

	"core/commands/internal/way"
	"core/storage"
)

// talkWord opens the window with the manager. The user has seen this word but not
// chosen it; they type nothing themselves, an AI opens the window for them. It
// stands only here.
const talkWord = "talk"

var _ = command(talkWord, "core "+talkWord+"                                      with the manager, in the project's folder", talk)

// talk turns the caller's terminal into the conversation with the manager. Only
// the folder says which project.
func talk(p Parts, r way.Request) way.Answer {
	if len(r.Words) != 1 {
		return refused(errForm)
	}
	project, err := projectHere(p, r)
	if err != nil {
		return refused(err)
	}
	var attach []string
	err = p.Store.Act(func(a *storage.Act) error {
		var ok bool
		if attach, ok = p.Agents.Talk(a, project, "manager"); !ok {
			return errors.New("There is no role manager.")
		}
		return nil
	})
	if err != nil {
		return refused(err)
	}
	return way.Answer{Become: attach}
}
