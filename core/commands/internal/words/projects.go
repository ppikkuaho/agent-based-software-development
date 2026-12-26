package words

import (
	"fmt"

	"core/commands/internal/way"
	"core/storage"
)

var _ = command("projects", "core projects                                  every project: its folder, and how many builders it has at once", listProjects)

// listProjects asks nobody who he is, because it also serves whoever looks for the folder of a project.
func listProjects(p Parts, r way.Request) way.Answer {
	if len(r.Words) != 1 {
		return refused(r, errForm)
	}
	all := p.Projects.List()
	if len(all) == 0 {
		return way.Answer{Text: "There is no project yet.\n"}
	}
	said := ""
	p.Store.Act(func(a *storage.Act) error {
		for _, project := range all {
			folder := project.Folder
			if !project.There {
				folder += " (not there now)"
			}
			said += fmt.Sprintf("%s: %s, builders: %d\n", project.Name, folder, p.Tracker.Orders(a, project.Name))
		}
		return nil
	})
	return way.Answer{Text: said}
}
