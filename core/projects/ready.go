package projects

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// principles is a copy of docs/principles.md, because Go builds in only what lies
// here. A check in project.json compares the two.
//
//go:embed principles.md
var principles string

const principlesFile = "docs/principles.md"

// makeReady refuses a folder whose main is not all that belongs to the project.
// One that is empty gets its Git.
func makeReady(folder string) error {
	for _, settle := range []func(folder string) error{haveGit, onMain, whole, allCommitted} {
		if err := settle(folder); err != nil {
			return err
		}
	}
	return nil
}

func haveGit(folder string) error {
	if _, err := os.Stat(filepath.Join(folder, ".git")); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	files, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	names := ""
	for _, file := range files {
		if name := file.Name(); name != ".gui2" && name != ".DS_Store" {
			names += name + "\n"
		}
	}
	if names != "" {
		return fmt.Errorf("It has files and no Git:\n%sSettle with the user what belongs to the project. Then git init -b main there, and commit it.", names)
	}
	_, err = git(folder, "init", "--quiet", "-b", "main")
	return err
}

func onMain(folder string) error {
	branch, err := git(folder, "branch", "--show-current")
	if err != nil {
		return err
	}
	switch branch = strings.TrimSpace(branch); branch {
	case "main":
		return nil
	case "":
		return errors.New("It is on no branch, and a project begins with main. Settle with the user which commit is right.")
	default:
		return fmt.Errorf("It is on the branch %s, and a project begins with main. Settle with the user which branch is right.", branch)
	}
}

func whole(folder string) error {
	short, err := git(folder, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if short == "true\n" { // Git fetches nothing from it, and calls that good
		return errors.New("Its history is cut short, and a project needs all of it: git fetch --unshallow there.")
	}
	return nil
}

func allCommitted(folder string) error {
	status := []string{"status", "--porcelain", "--", ".", ":(exclude).gui2", ":(exclude,glob)**/.DS_Store"}
	ignored := ""
	if there, err := os.ReadFile(filepath.Join(folder, principlesFile)); err == nil && !hasPrinciples(folder) {
		if strings.HasPrefix(principles, string(there)) { // ours, from a try that was cut off
			status = append(status, ":(exclude)"+principlesFile)
		} else {
			ignored = "!! " + principlesFile + "\n" // unless status names it; addPrinciples would write over it
		}
	}
	open, err := git(folder, status...)
	if err != nil {
		return err
	}
	if open == "" {
		open = ignored
	}
	if open != "" {
		return fmt.Errorf("Not committed:\n%sSettle with the user what belongs to the project, and commit it. What does not belong goes into .gitignore or out of the folder.", open)
	}
	return nil
}

// hasPrinciples says whether the last commit has them. Without a commit it is false.
func hasPrinciples(folder string) bool {
	_, err := git(folder, "cat-file", "-e", "HEAD:"+principlesFile)
	return err == nil
}

// addPrinciples is the only thing that a new project changes in the person's files.
func addPrinciples(folder string) error {
	if hasPrinciples(folder) {
		return nil
	}
	file := filepath.Join(folder, principlesFile)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(principles), 0644); err != nil {
		return err
	}
	if _, err := git(folder, "add", "--force", "--", principlesFile); err != nil {
		return err
	}
	_, err := git(folder, "commit", "--quiet", "--no-gpg-sign", "-m", "The principles, as they come with GUI 2", "--", principlesFile)
	return err
}

// fill brings main of folder into the bare repository, which it makes if it is missing.
func fill(repository, folder string) error {
	if _, err := git(folder, "init", "--quiet", "--bare", "-b", "main", repository); err != nil {
		return err
	}
	_, err := git(repository, "fetch", "--quiet", folder, "refs/heads/main:refs/heads/main") // only goes forward
	return err
}

// git runs one command in folder, without the hooks there, and gives what it
// printed. Git waits for
// its own tidying: in the background that loses its lock, and piles up.
// No setting of the user hides a new file from it. A commit that it makes is
// by GUI 2.
func git(folder string, words ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "maintenance.autoDetach=false",
		"-c", "status.showUntrackedFiles=normal", "-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost"}, words...)...)
	cmd.Dir = folder
	var why strings.Builder
	cmd.Stderr = &why
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w\n%s", words[0], folder, err, why.String())
	}
	return string(out), nil
}
