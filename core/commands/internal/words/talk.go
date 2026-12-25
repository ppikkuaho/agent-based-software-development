package words

import (
	"errors"
	"fmt"

	"core/commands/internal/way"
	"core/storage"
)

// talkWord is what the person types. The owner has not chosen it yet; it stands
// only here.
const talkWord = "talk"

var _ = command(talkWord, "core "+talkWord+"                                      with the manager, in the project's folder", talk)

// talk turns the caller's terminal into the conversation with the manager. Only
// the folder says which project, because the person has no CORE_AGENT and no
// CORE_PROJECT.
func talk(p Parts, r way.Request) way.Answer {
	if len(r.Words) != 1 {
		return refused(errForm)
	}
	project := p.Project(r.Dir)
	if project == "" {
		return refused(fmt.Errorf("%s belongs to no project. Go to the project's folder and say core %s there.", r.Dir, talkWord))
	}
	var attach []string
	err := p.Store.Act(func(a *storage.Act) error {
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
