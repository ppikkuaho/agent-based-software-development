package projects

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// markName is the file in the Git of a project's folder that has the name of the project.
// It lies there because a clone then lacks it and Git never shows it.
const markName = "gui2-project"

// markPath is where the mark of folder lies: where git rev-parse --git-dir says. Git is
// not asked, because Documents wants to know every second, inside an act.
func markPath(folder string) (string, error) {
	path := filepath.Join(folder, ".git")
	about, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !about.IsDir() { // in a worktree it is a file that names the place
		text, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		path = strings.TrimSpace(strings.TrimPrefix(string(text), "gitdir:"))
		if !filepath.IsAbs(path) {
			path = filepath.Join(folder, path)
		}
	}
	return filepath.Join(path, markName), nil
}

// A copy of a linked worktree can still point at the original's index and mark.
// A copy of the mark in a Git directory of its own does not tie the two together.
func (l *list) separateCheckout(folder string) error {
	path, err := markPath(folder)
	if errors.Is(err, fs.ErrNotExist) { // a new folder has no Git yet
		return nil
	}
	if err != nil {
		return err
	}
	for _, p := range l.get() {
		other, err := markPath(p.Folder)
		// If its Git cannot be found, that project is away.
		if err == nil && same(filepath.Dir(path), filepath.Dir(other)) && !same(folder, p.Folder) && p.away() == "" {
			return fmt.Errorf("%s shares its Git index and mark with %s, the folder of the project %s. Nothing was done.", folder, p.Folder, p.Name)
		}
	}
	return nil
}

// readMark gives the name of the project that folder is marked for. "": it has no mark.
func readMark(folder string) (string, error) {
	path, err := markPath(folder)
	var text []byte
	if err == nil {
		text, err = os.ReadFile(path)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return strings.TrimSuffix(string(text), "\n"), nil
}

// writeMark marks folder for the project, whatever its mark was.
func writeMark(folder, project string) error {
	path, err := markPath(folder)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(project+"\n"), 0644)
}

// away says why p has no folder now, as the end of a sentence about the recorded place.
// "": the folder is there, and has the mark of p.
func (p project) away() string {
	if about, err := os.Stat(p.Folder); err != nil || !about.IsDir() {
		return "is not there now"
	}
	mark, err := readMark(p.Folder)
	switch {
	case err != nil:
		return "has a mark that cannot be read: " + err.Error()
	case mark == "":
		return "has no mark of a project"
	case !same(mark, p.Name):
		return "has the mark of " + mark
	}
	return ""
}

// none is the error of whoever needs the folder of p while it has none, and else nil.
func (p project) none() error {
	why := p.away()
	if why == "" {
		return nil
	}
	return fmt.Errorf("The project %s has no folder now: %s %s. Settle with the user which folder is the project's. Then core projects move %s FOLDER, also if it is this one.",
		p.Name, p.Folder, why, quote(p.Name))
}

// same says whether two paths lead to the same place, also through a link or, on the
// disk of a Mac, with other capitals.
func same(one, other string) bool {
	if one == other {
		return true
	}
	a, err := os.Stat(one)
	b, err2 := os.Stat(other)
	return err == nil && err2 == nil && os.SameFile(a, b)
}
