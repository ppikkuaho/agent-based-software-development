package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// Operations locates private operating data outside both the canonical
// workspace and its ticket checkouts. Setup never creates production state.
func (p Project) Operations() (string, error) {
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
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if err := checkDir(root); err != nil {
		return "", err
	}
	return canonical(root)
}
