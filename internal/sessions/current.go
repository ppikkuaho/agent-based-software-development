// Package sessions translates Freehand session facts into project references.
package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/project"
)

// Current runs inside the interactive agent's shell, from any folder and also
// after the turn that started the command.
// This verifies the inherited reference, not the user's decision to bind it.
func Current() (project.Session, error) { return current(true) }

// Worker checks the actual headless session. Work must still match the
// reference against its assignment before acting on a worker command.
func Worker() (project.Session, error) { return current(false) }

func current(interactive bool) (project.Session, error) {
	dir := os.Getenv("FREEHAND_SESSION")
	if !filepath.IsAbs(dir) {
		return project.Session{}, errors.New("current Freehand session directory required")
	}
	home, err := freehandHome()
	if err != nil {
		return project.Session{}, err
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return project.Session{}, err
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return project.Session{}, err
	}
	ref := project.Session{Home: home, ID: filepath.Base(dir)}
	if actual != filepath.Join(home, "sessions", ref.ID) {
		return project.Session{}, errors.New("Freehand home and session directory do not match")
	}
	var meta struct {
		ID, Cwd     string
		Interactive *bool
	}
	if err := readJSON(filepath.Join(actual, "session.json"), &meta); err != nil {
		return project.Session{}, err
	}
	if meta.ID != ref.ID || meta.Interactive == nil || *meta.Interactive != interactive || !filepath.IsAbs(meta.Cwd) {
		return project.Session{}, fmt.Errorf("not the expected Freehand session %s", ref.ID)
	}
	return ref, nil
}

// freehandHome is GUI 2's own, where its login and provider are, unless another
// one is named. In every agent's shell the real one is named, so a test gets an
// error for that folder and all in it.
func freehandHome() (string, error) {
	home := os.Getenv("FREEHAND_HOME")
	if home == "" {
		user, err := project.Home()
		return filepath.Join(user, ".local", "share", "gui2", "freehand"), err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("Freehand home must be absolute")
	}
	if person := project.RealHomeInTest(); person != "" {
		inside, err := filepath.Rel(filepath.Join(person, ".local", "share", "gui2", "freehand"), home)
		if err == nil && filepath.IsLocal(inside) {
			return "", fmt.Errorf("FREEHAND_HOME is in the real folder of all agents, %s: set FREEHAND_HOME in the test, as with t.Setenv(\"FREEHAND_HOME\", t.TempDir())", home)
		}
	}
	return home, nil
}

func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
