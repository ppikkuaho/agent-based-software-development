// Package repository is all that the merge queue asks of Git and of a project's
// project.json. It knows nothing of changes, runs or records.
package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strings"
)

// Repository is the bare repository that holds a project's main. Commits are
// given and named by their full hash.
type Repository struct{ path string }

// Check is all that has to be run for a change, as one command. Without Run
// nothing has to.
type Check struct {
	Run    string
	Checks string // those in Run as project.json has them, to be read
}

// NoCheck is the error of Check for a commit that names no checks or has no
// project.json. Whoever handed it in learns from it how to write one.
var NoCheck = errors.New(`project.json names no checks, and nothing gets to main without one. It lies at the top of the repository; the change that brings it is checked with it.
{"checks": [{"run": "go vet ./... && go test ./...", "uses": ["cmd", "go.mod"]}], "prepare": "sh prepare.sh", "limit": 300, "on": "linux"}
Only "run" is needed. uses: the files and folders a check depends on; without it, it always runs. prepare: makes a machine ready, before every run. limit: seconds until a run on a copy is ended. on: linux or mac, if the checks need one of them.
No test yet? Check what can already fail, such as the build. A command that cannot fail checks nothing.`)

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

// Touched are the files that differ between joined and its first parent, which it
// was joined with.
func (r Repository) Touched(joined string) ([]string, error) {
	return r.differ(joined+"^1", joined)
}

// differ gives the files that do. One that was moved counts under both names.
func (r Repository) differ(from, to string) ([]string, error) {
	out, err := r.git("diff-tree", "-r", "-z", "--name-only", "--no-renames", from, to)
	return strings.FieldsFunc(out, func(c rune) bool { return c == 0 }), err
}

// Check is what the project.json of the commit wants to have run for the files
// that differ between main and joined: each check that uses one of them or names no uses, and all
// if project.json is among them. What else stands there is let through.
func (r Repository) Check(commit, main, joined string) (Check, error) {
	touched, err := r.differ(main, joined)
	if err != nil {
		return Check{}, err
	}
	out, err := r.git("cat-file", "blob", commit+":project.json")
	if err != nil {
		// Git ends with the same number for every failure of cat-file.
		if files, unread := r.git("ls-tree", commit, "project.json"); unread == nil && files == "" {
			return Check{}, NoCheck
		}
		return Check{}, err
	}
	var says struct {
		Checks []struct {
			Run  string
			Uses []string
		}
	}
	if err := json.Unmarshal([]byte(out), &says); err != nil {
		return Check{}, fmt.Errorf("project.json of %s: %w", commit, err)
	}
	if len(says.Checks) == 0 {
		return Check{}, NoCheck
	}
	var needed, named []string
	for _, c := range says.Checks {
		if strings.TrimSpace(c.Run) == "" { // An empty command would be green.
			return Check{}, NoCheck
		}
		if len(c.Uses) == 0 || slices.ContainsFunc(touched, func(file string) bool {
			return file == "project.json" || slices.ContainsFunc(c.Uses, func(use string) bool { return below(file, use) })
		}) {
			needed = append(needed, "(\n"+c.Run+"\n)\n") // so that each begins in the root of the files
			named = append(named, c.Run)
		}
	}
	// Not with && or ||, which would switch off a set -e inside the check.
	run := strings.Join(needed, "red=$?; [ $red = 0 ] || exit $red\n")
	return Check{run, strings.Join(named, "; ")}, nil
}

// below says whether file is the one at place, or in the folder there.
func below(file, place string) bool {
	place = path.Clean(place)
	return file == place || strings.HasPrefix(file, place+"/")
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
