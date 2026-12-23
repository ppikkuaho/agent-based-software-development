// Package sessions translates Freehand session facts into project references.
package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"gui2/internal/project"
)

// Current runs inside the interactive agent's shell, during a locked turn.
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
	var cfg struct{ Workdir string }
	if err := readJSON(filepath.Join(actual, "config.json"), &cfg); err != nil {
		return project.Session{}, err
	}
	wd, err := os.Getwd()
	if err != nil {
		return project.Session{}, err
	}
	if !filepath.IsAbs(cfg.Workdir) {
		return project.Session{}, errors.New("missing absolute Freehand workdir")
	}
	launch, err := filepath.EvalSymlinks(cfg.Workdir)
	if err != nil {
		return project.Session{}, err
	}
	shell, err := filepath.EvalSymlinks(wd)
	if err != nil {
		return project.Session{}, err
	}
	if launch != shell {
		return project.Session{}, fmt.Errorf("run the command from Freehand's shell directory %s, not %s", launch, shell)
	}
	// Freehand 0.1.5 holds .state/session.lock only while running a turn.
	lock, err := os.Open(filepath.Join(actual, ".state", "session.lock"))
	if err != nil {
		return project.Session{}, err
	}
	defer lock.Close()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if err == nil {
		return project.Session{}, errors.New("Freehand session has no active turn")
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return project.Session{}, err
	}
	return ref, nil
}

func freehandHome() (string, error) {
	home := os.Getenv("FREEHAND_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		return filepath.Join(user, ".freehand"), err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("Freehand home must be absolute")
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
