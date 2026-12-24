// Package project owns the local manager association and canonical project records.
package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Session is supplied by Sessions, never selected by directory recency.
type Session struct{ Home, ID string }

type Binding struct {
	Name      string
	Workspace string // Canonical project reference; names need not be unique.
	Manager   Session
}

type Project struct {
	Binding
	Records Records
}

// Establish is called only on the user's decision to start a project. With no
// explicit name the agent gets a display name from the canonical workspace.
func Establish(manager Session, name, workspace string) (Project, error) {
	if !filepath.IsAbs(manager.Home) || manager.ID == "" || workspace == "" {
		return Project{}, errors.New("absolute session home, session ID and workspace required")
	}
	dir, err := registry()
	if err != nil {
		return Project{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Project{}, err
	}
	lock, err := exclusive(dir)
	if err != nil {
		return Project{}, err
	}
	defer lock.Close()
	root, err := canonical(workspace)
	if errors.Is(err, fs.ErrNotExist) {
		// Check the reverse association before touching an unowned destination.
		if prior, err := lookup(dir, "", manager); err == nil {
			return Project{}, fmt.Errorf("session already bound to %s", prior.Workspace)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Project{}, err
		}
		if err := os.MkdirAll(workspace, 0700); err != nil {
			return Project{}, err
		}
		root, err = canonical(workspace)
	}
	if err != nil {
		return Project{}, err
	}
	if name == "" {
		name = filepath.Base(root)
	}
	binding := Binding{name, root, manager}
	prior, err := lookup(dir, root, manager)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Reserve both identities before creating any records. A retry can
		// distinguish owned drafts from an unrelated pre-existing directory.
		if _, err := os.Lstat(recordDir(root)); err == nil {
			return Project{}, fmt.Errorf("unrelated project records at %s", recordDir(root))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Project{}, err
		}
		data, err := json.Marshal(binding)
		if err != nil {
			return Project{}, err
		}
		if err := publishBinding(dir, data); err != nil {
			return Project{}, err
		}
	case err != nil:
		return Project{}, err
	case prior != binding:
		return Project{}, fmt.Errorf("conflicting project association: %s belongs to %s (%s)", prior.Workspace, prior.Manager.ID, prior.Manager.Home)
	}
	p := Project{binding, locations(root)}
	return p, p.prepare()
}

// Open is read-only. In particular it never repairs a missing steering file.
func Open(workspace string) (Project, error) {
	root, err := canonical(workspace)
	if err != nil {
		return Project{}, err
	}
	dir, err := registry()
	if err != nil {
		return Project{}, err
	}
	b, err := lookup(dir, root, Session{})
	if err != nil {
		return Project{}, fmt.Errorf("open project %s: %w", root, err)
	}
	return Project{b, locations(root)}, nil
}

func canonical(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// One local file per association, outside worktrees and Freehand's home. A
// scan lets setup check both directions without a second writable index.
func registry() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "gui2", "projects"), nil
}

// lookup fails for a file that cannot be read only if no other one matches: it
// could be the one.
func lookup(dir, workspace string, manager Session) (Binding, error) {
	missing := fs.ErrNotExist
	for b, err := range bindings(dir) {
		switch {
		case err != nil:
			missing = err
		case b.Workspace == workspace || b.Manager == manager:
			return b, nil
		}
	}
	return Binding{}, missing
}

// All is the list of projects. One that cannot be read there has an error in
// its place, which names its file.
func All() iter.Seq2[Project, error] {
	dir, err := registry()
	if err != nil {
		return func(yield func(Project, error) bool) { yield(Project{}, err) }
	}
	return func(yield func(Project, error) bool) {
		for b, err := range bindings(dir) {
			if !yield(Project{b, locations(b.Workspace)}, err) {
				return
			}
		}
	}
}

func bindings(dir string) iter.Seq2[Binding, error] {
	return func(yield func(Binding, error) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			yield(Binding{}, err)
			return
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".json") && !yield(binding(filepath.Join(dir, entry.Name()))) {
				return
			}
		}
	}
}

func binding(file string) (b Binding, err error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return b, fmt.Errorf("read binding %s: %v", file, err)
	}
	if err := json.Unmarshal(data, &b); err != nil || b.Name == "" || !filepath.IsAbs(b.Workspace) || !filepath.IsAbs(b.Manager.Home) || b.Manager.ID == "" {
		return Binding{}, fmt.Errorf("invalid binding: %s", file)
	}
	return b, nil
}

func exclusive(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func publishBinding(dir string, data []byte) error {
	tmp, err := stage(dir, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Link(tmp, tmp+".json")
}
