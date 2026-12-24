package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gui2/docs"
)

type Records struct{ Charter, CurrentWork, Design, Decisions, Practice, Archive string }

func recordDir(root string) string { return filepath.Join(root, ".gui2") }

func locations(root string) Records {
	path := func(name string) string { return filepath.Join(recordDir(root), name+".md") }
	return Records{Charter: path("charter"), CurrentWork: path("current-work"), Design: path("design"), Decisions: path("decisions"), Practice: path("practice"), Archive: path("archive")}
}

func (p Project) prepare() error {
	dir := recordDir(p.Workspace)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := checkDir(dir); err != nil {
		return err
	}
	r := p.Records
	for _, draft := range []struct{ path, text string }{
		{r.Charter, charter}, {r.CurrentWork, currentWork}, {r.Design, design}, {r.Decisions, decisions}, {r.Practice, practice}, {r.Archive, "# Completed work\n"},
	} {
		info, err := os.Lstat(draft.path)
		if err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unrelated file at %s", draft.path)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := create(draft.path, draft.text); err != nil {
			return err
		}
	}
	principles := filepath.Join(p.Workspace, "docs", "principles.md")
	if err := os.MkdirAll(filepath.Dir(principles), 0755); err != nil {
		return err
	}
	if err := create(principles, docs.Principles); !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil // the project has its own
}

func create(path, text string) error {
	tmp, err := stage(filepath.Dir(path), []byte(text))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Link(tmp, path)
}

func checkDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected project directory, not link or file: %s", dir)
	}
	return nil
}

// Stage a whole file beside its destination. Publish with link for creation
// or rename for a checked replacement; never expose a half-written draft.
func stage(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".gui2-")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
