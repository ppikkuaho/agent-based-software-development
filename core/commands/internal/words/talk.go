package words

import (
	"errors"

	"core/commands/internal/way"
	"core/storage"
)

var _ = command("talk", "core talk                                      with the manager, in the project's folder", talk)

// talk turns the caller's terminal into the conversation with the manager. Only
// the folder says which project.
func talk(p Parts, r way.Request) way.Answer {
	if len(r.Words) != 1 {
		return refused(r, errForm)
	}
	project, err := projectHere(p, r)
	if err != nil {
		return refused(r, err)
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
		return refused(r, err)
	}
	return way.Answer{Become: attach}
}
