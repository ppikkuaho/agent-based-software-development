package words

import (
	"fmt"

	"core/commands/internal/way"
	"core/storage"
)

var _ = command("projects", "core projects                                  every project: its folder, and how many builders it has at once\n"+
	"core projects move NAME FOLDER                 FOLDER is the folder of the project NAME from now on; only if the user has said so", listOrMove)

func listOrMove(p Parts, r way.Request) way.Answer {
	switch {
	case len(r.Words) == 1:
		return listProjects(p)
	case len(r.Words) == 4 && r.Words[1] == "move":
		return moveProject(p, r)
	}
	return refused(r, errForm)
}

func moveProject(p Parts, r way.Request) way.Answer {
	name, folder := r.Words[2], absolute(r, r.Words[3])
	if err := p.Projects.Move(name, folder); err != nil {
		return refused(r, err)
	}
	return way.Answer{Text: fmt.Sprintf("The folder of %s is %s from now on.\n", name, folder)}
}

// listProjects asks nobody who he is, because it also serves whoever looks for the folder of a project.
func listProjects(p Parts) way.Answer {
	all := p.Projects.List()
	if len(all) == 0 {
		return way.Answer{Text: "There is no project yet.\n"}
	}
	said := ""
	p.Store.Act(func(a *storage.Act) error {
		for _, project := range all {
			folder := project.Folder
			if project.Away != "" {
				folder += " (" + project.Away + ")"
			}
			said += fmt.Sprintf("%s: %s, builders: %d\n", project.Name, folder, p.Tracker.Orders(a, project.Name))
		}
		return nil
	})
	return way.Answer{Text: said}
}
