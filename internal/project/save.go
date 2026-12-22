package project

import (
	"errors"
	"fmt"
	"os"
)

// Conflict leaves the replacement in a private file for reconsideration.
type Conflict struct{ Proposal string }

func (c *Conflict) Error() string {
	return fmt.Sprintf("steering changed; reconsider the proposal at %s", c.Proposal)
}

// Save compares the author's original document, not a base silently refreshed
// by a tool. Ordinary editors can still race the final comparison and rename.
func (p Project) Save(base Document, replacement string) (Document, error) {
	paths := locations(p.Workspace)
	if base.Path != paths.Charter && base.Path != paths.CurrentWork {
		return Document{}, errors.New("not a steering document for this project")
	}
	next, err := document(base.Path, []byte(replacement))
	if err != nil {
		return Document{}, err
	}
	lock, err := p.lockSteering()
	if err != nil {
		return Document{}, err
	}
	defer lock.Close()
	proposal, err := stage(lock.Name(), []byte(replacement))
	if err != nil {
		return Document{}, err
	}
	live, err := readDocument(base.Path)
	if err == nil && live != base {
		return Document{}, &Conflict{proposal}
	}
	if err == nil {
		err = os.Rename(proposal, base.Path)
	}
	if err != nil {
		return Document{}, fmt.Errorf("save failed; proposal retained at %s: %w", proposal, err)
	}
	return next, nil
}
