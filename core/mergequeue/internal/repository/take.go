package repository

import (
	"fmt"
	"strings"
)

// changeRefs has a ref for each commit that was taken, so that Git keeps it.
const changeRefs = "refs/changes/"

// Uncommitted is the error of Take for a folder in which something is not committed:
// the lines of git status that name it.
type Uncommitted string

func (u Uncommitted) Error() string { return "not committed:\n" + string(u) }

// Take gives the commit of folder, if everything there is in it, and keeps it here.
func (r Repository) Take(folder string) (string, error) {
	in := func(args ...string) (string, error) {
		out, words, err := run(folder, "", args...)
		if err != nil {
			return "", fmt.Errorf("git %s in %s: %w\n%s", args[0], folder, err, words)
		}
		return out, nil
	}
	// The user may have set that Git hides new files. One would then be missing on main.
	open, err := in("status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return "", err
	}
	if open != "" {
		return "", Uncommitted(open)
	}
	head, err := in("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(head)
	if _, err := in("push", "--quiet", r.path, commit+":"+changeRefs+commit); err != nil {
		return "", err
	}
	return commit, nil
}

// Forget removes the refs of the commits that main has, because main keeps those.
func (r Repository) Forget() error {
	deletes, err := r.git("for-each-ref", "--format=delete %(refname)", "--merged="+mainRef, changeRefs)
	if err != nil {
		return err
	}
	_, words, err := run("", deletes, "--git-dir", r.path, "update-ref", "--stdin")
	if err != nil {
		return fmt.Errorf("git update-ref: %w: %s", err, words)
	}
	return nil
}
