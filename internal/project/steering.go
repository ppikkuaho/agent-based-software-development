package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
	"unicode/utf8"
)

// Document identifies the exact Markdown the author saw, not the last time
// some tool happened to open the file.
type Document struct{ Path, Text, Revision string }
type Steering struct{ Charter, CurrentWork Document }

// ForManager returns nil for a conversation that has no project yet.
func ForManager(manager Session) (*Project, error) {
	dir, err := registry()
	if err != nil {
		return nil, err
	}
	b, err := lookup(dir, "", manager)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Project{b, locations(b.Workspace)}, nil
}

// ForRequest returns nil only for a conversation that has no project yet.
// This stage needs only full snapshots: Sessions decides when context resets.
func ForRequest(manager Session) (*Steering, error) {
	p, err := ForManager(manager)
	if err != nil || p == nil {
		return nil, err
	}
	pair, err := p.ReadSteering()
	if err != nil {
		return nil, err
	}
	return &pair, nil
}

// Edit is a version of a steering file that the manager does not know.
type Edit struct {
	File     string // As in Steering: Charter or CurrentWork.
	Revision string
	Changed  time.Time // The file's own time.
}

// Edited compares both files with the revision of each that the manager knows.
func Edited(manager Session, known map[string]string) ([]Edit, error) {
	p, err := ForManager(manager)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("manager association missing")
	}
	pair, err := p.ReadSteering()
	if err != nil {
		return nil, err
	}
	var edits []Edit
	for _, f := range []struct {
		name string
		doc  Document
	}{{"Charter", pair.Charter}, {"CurrentWork", pair.CurrentWork}} {
		if f.doc.Revision == known[f.name] {
			continue
		}
		info, err := os.Stat(f.doc.Path)
		if err != nil {
			return nil, err
		}
		edits = append(edits, Edit{f.name, f.doc.Revision, info.ModTime()})
	}
	return edits, nil
}

func (p Project) lockSteering() (*os.File, error) {
	root, err := canonical(p.Workspace)
	if err != nil {
		return nil, err
	}
	if root != p.Workspace {
		return nil, fmt.Errorf("project workspace changed: %s", p.Workspace)
	}
	dir := recordDir(root)
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	return exclusive(dir)
}

func (p Project) ReadSteering() (Steering, error) {
	lock, err := p.lockSteering()
	if err != nil {
		return Steering{}, err
	}
	defer lock.Close()
	read := func() (Steering, error) {
		charter, err := readDocument(p.Records.Charter)
		if err != nil {
			return Steering{}, err
		}
		work, err := readDocument(p.Records.CurrentWork)
		if err != nil {
			return Steering{}, err
		}
		return Steering{charter, work}, nil
	}
	// The directory lock covers our own writers, not ordinary editors. Reject
	// observable changes across the pair rather than deliver half an update.
	pair, err := read()
	if err != nil {
		return Steering{}, err
	}
	again, err := read()
	if err != nil {
		return Steering{}, err
	}
	if pair != again {
		return Steering{}, errors.New("steering changed while reading; retry")
	}
	return pair, nil
}

func readDocument(path string) (Document, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Document{}, err
	}
	if !info.Mode().IsRegular() {
		return Document{}, fmt.Errorf("not a regular steering file: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Document{}, err
	}
	return document(path, data)
}

func document(path string, data []byte) (Document, error) {
	if !utf8.Valid(data) {
		return Document{}, fmt.Errorf("invalid UTF-8 in %s", path)
	}
	return Document{path, string(data), fmt.Sprintf("%x", sha256.Sum256(data))}, nil
}
