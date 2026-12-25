// Package repository is all that the merge queue asks of Git and of a project's
// project.json. It knows nothing of changes, runs or records.
package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Repository is the bare repository that holds a project's main. Commits are
// given and named by their full hash.
type Repository struct{ path string }

// Check is what a commit says about its own check.
type Check struct {
	Run   string `json:"check"`
	Limit int    `json:"limit"` // seconds
}

// NoCheck is the error of Check for a commit that has no project.json, in Git's
// words.
type NoCheck struct{ error }

const mainRef = "refs/heads/main"

// At is the repository at the path project.
func At(project string) Repository { return Repository{project} }

// Main is the commit that main is at.
func (r Repository) Main() (string, error) {
	out, err := r.git("rev-parse", "--verify", mainRef)
	return strings.TrimSpace(out), err
}

// Has says whether main has the commit already. A commit that does not exist is
// an error.
func (r Repository) Has(main, commit string) (bool, error) {
	_, err := r.git("merge-base", "--is-ancestor", commit, main)
	if exitCode(err) == 1 {
		return false, nil
	}
	return err == nil, err
}

// Join makes a commit with main as its first and commit as its second parent,
// on no branch. If they are in conflict it makes none and names the files.
func (r Repository) Join(main, commit string) (joined string, conflicts []string, err error) {
	// With -z the names come as they are: the tree, the files, and an empty
	// field before the messages.
	out, err := r.git("merge-tree", "--write-tree", "--name-only", "-z", main, commit)
	tree, rest, _ := strings.Cut(out, "\x00")
	if exitCode(err) == 1 && tree != "" { // Without a tree a commit does not exist.
		names, messages, _ := strings.Cut("\x00"+rest, "\x00\x00")
		if names == "" { // Some conflicts of renamed folders are in no file.
			return "", nil, fmt.Errorf("a conflict in no single file: %s", strings.ReplaceAll(messages, "\x00", " "))
		}
		return "", strings.Split(names[1:], "\x00"), nil
	}
	if err != nil {
		return "", nil, err
	}
	out, err = r.git("commit-tree", tree, "-p", main, "-p", commit, "-m", "Merge "+commit)
	return strings.TrimSpace(out), nil, err
}

// Check reads the check from the project.json of the commit. Without that file
// the error is a NoCheck.
func (r Repository) Check(commit string) (Check, error) {
	out, err := r.git("cat-file", "blob", commit+":project.json")
	if err != nil {
		// Git ends with the same number for every failure of cat-file.
		if files, unread := r.git("ls-tree", commit, "project.json"); unread == nil && files == "" {
			return Check{}, NoCheck{err}
		}
		return Check{}, err
	}
	var c Check
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		return Check{}, fmt.Errorf("project.json of %s: %w", commit, err)
	}
	if strings.TrimSpace(c.Run) == "" { // An empty command would be green.
		return Check{}, errors.New("project.json names no checks")
	}
	return c, nil
}

// Move moves main from one commit to the other, and only from that one. There
// means that main is at to, also if it was before. False without an error means
// that somebody else moved main elsewhere, and it stays there. If Git refuses
// although main is still at from, that is an error.
func (r Repository) Move(from, to string) (there bool, err error) {
	// Git compares and moves in one step, so nobody's commit can come between.
	_, err = r.git("update-ref", mainRef, to, from)
	if err == nil {
		return true, nil
	}
	now, unread := r.Main()
	switch {
	case unread != nil:
		return false, errors.Join(err, unread)
	case now == to:
		return true, nil
	case now == from:
		return false, err
	}
	return false, nil
}

func (r Repository) git(args ...string) (string, error) {
	return git([]string{"--git-dir", r.path}, args...)
}

// git runs one command in the repository that place, an option of Git, names. It
// runs without the hooks there, and gives what it printed, also beside an error. A
// worker has no name for Git, so it comes along.
func git(place []string, args ...string) (string, error) {
	cmd := exec.Command("git", slices.Concat(place, []string{"-c", "core.hooksPath=/dev/null",
		"-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost"}, args)...)
	var words strings.Builder
	cmd.Stderr = &words
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(words.String()))
	}
	return string(out), err
}

// exitCode is the number that a command ended with, or -1 if err has none.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
