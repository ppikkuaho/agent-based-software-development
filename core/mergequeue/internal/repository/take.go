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

// Take gives the commit of folder, if everything there is in it, and keeps it here. The
// settings of the folder can name programs that Git starts, so whatever goes by them runs
// behind box, the words that Machines gives for it.
func (r Repository) Take(folder string, box []string) (string, error) {
	in := func(args ...string) (string, error) {
		out, words, err := run(box, folder, "", args...)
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
	said, err := in("rev-parse", "HEAD", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	commit, its, _ := strings.Cut(strings.TrimSpace(said), "\n")
	var reads string // the half of Git that reads the folder, for a shell
	for _, word := range append(box[:len(box):len(box)], "git-upload-pack") {
		reads += "'" + strings.ReplaceAll(word, "'", `'\''`) + "' "
	}
	_, err = git([]string{"--git-dir", r.path, "-c", "protocol.version=2"}, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
		"--upload-pack", reads, its, commit+":"+changeRefs+commit)
	return commit, err
}

// Forget removes the refs of the commits that main has, because main keeps those.
func (r Repository) Forget() error {
	deletes, err := r.git("for-each-ref", "--format=delete %(refname)", "--merged="+mainRef, changeRefs)
	if err != nil {
		return err
	}
	_, words, err := run(nil, "", deletes, "--git-dir", r.path, "update-ref", "--stdin")
	if err != nil {
		return fmt.Errorf("git update-ref: %w: %s", err, words)
	}
	return nil
}
