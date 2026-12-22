package project

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Retain freezes supplied handoff material, not a path that might change
// while a job is waiting for review. It does not publish or release work.
func (p Project) Retain(text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New("empty handoff material")
	}
	root, err := p.Operations()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "revisions")
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err = checkDir(dir); err != nil {
		return "", err
	}
	doc, err := document("handoff", []byte(text))
	if err != nil {
		return "", err
	}
	tmp, err := stage(dir, []byte(text))
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err = os.Link(tmp, filepath.Join(dir, doc.Revision)); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if _, err = p.Revision(doc.Revision); err != nil {
		return "", err
	}
	return doc.Revision, nil
}

// Revision verifies the retained bytes on every read. A changed or missing
// file is a discrepancy, never an invitation to reread the working copy.
func (p Project) Revision(ref string) (string, error) {
	if data, err := hex.DecodeString(ref); err != nil || len(data) != 32 || hex.EncodeToString(data) != ref {
		return "", errors.New("invalid handoff revision")
	}
	root, err := p.ExistingOperations()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "revisions")
	if err = checkDir(dir); err != nil {
		return "", err
	}
	doc, err := readDocument(filepath.Join(dir, ref))
	if err != nil {
		return "", err
	}
	if doc.Revision != ref {
		return "", errors.New("retained handoff content changed")
	}
	return doc.Text, nil
}
