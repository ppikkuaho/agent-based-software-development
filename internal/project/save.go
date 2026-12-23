package project

import (
	"errors"
	"fmt"
	"os"
)

// Conflict identifies the private proposal and the version that defeated it.
type Conflict struct {
	Proposal string
	Current  Document
}

// SaveForManager resolves the active association without refreshing the basis
// for the edit. Save checks that the original path still belongs to it.
func SaveForManager(manager Session, base Document, replacement string) (Document, error) {
	p, err := ForManager(manager)
	if err != nil {
		return Document{}, err
	}
	if p == nil {
		return Document{}, errors.New("manager association missing")
	}
	return p.Save(base, replacement)
}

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
		return Document{}, &Conflict{Proposal: proposal, Current: live}
	}
	if err == nil {
		err = os.Rename(proposal, base.Path)
	}
	if err != nil {
		return Document{}, fmt.Errorf("save failed; proposal retained at %s: %w", proposal, err)
	}
	return next, nil
}
