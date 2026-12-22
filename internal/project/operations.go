package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// Operations locates private operating data outside both the canonical
// workspace and its ticket checkouts. Setup never creates production state.
func (p Project) Operations() (string, error) { return p.operations(true) }

// ExistingOperations lets inspection distinguish unused projects without
// creating a second state directory or silently repairing a missing one.
func (p Project) ExistingOperations() (string, error) { return p.operations(false) }

func (p Project) operations(create bool) (string, error) {
	current, err := Open(p.Workspace)
	if err != nil {
		return "", err
	}
	if current.Binding != p.Binding {
		return "", fmt.Errorf("project association changed: %s", p.Workspace)
	}
	dir, err := registry()
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(p.Workspace)))
	root := filepath.Join(dir, key)
	if create {
		if err := os.MkdirAll(root, 0700); err != nil {
			return "", err
		}
	}
	if err := checkDir(root); err != nil {
		return "", err
	}
	return canonical(root)
}
