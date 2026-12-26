package projects

import (
	"fmt"
	"strings"
)

// checkHistory returns nil if folder has the history of the project in repository: a first
// commit of what is checked out is on main. In a clone that was cut short, that is the
// oldest one it has. Other branches do not count, nor what only lies there: a version that
// went by the place alone has fetched main into whatever folder it found.
func checkHistory(folder, repository string) error {
	if _, err := markPath(folder); err != nil { // or Git would take the repository of a folder above
		return err
	}
	first, err := git(folder, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		return err
	}
	for _, commit := range strings.Fields(first) {
		if _, err := git(repository, "merge-base", "--is-ancestor", commit, "refs/heads/main"); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s does not have the history of %s", folder, repository)
}
