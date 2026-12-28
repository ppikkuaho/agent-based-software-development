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
// One that is empty gets its Git. One without principles gets ours.
func makeReady(folder string) error {
	for _, settle := range []func(folder string) error{haveGit, onMain, whole, addPrinciples} {
		if err := settle(folder); err != nil {
			return err
		}
	}
	return nil
}

func haveGit(folder string) error {
	path := filepath.Join(folder, ".git")
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() {
			return nil
		}
		// Git init can have stopped just after making .git. Anything in it is Git's to judge.
		if files, err := os.ReadDir(path); err != nil || len(files) != 0 {
			return nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	files, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	names := ""
	for _, file := range files {
		if name := file.Name(); name != ".git" && name != ".gui2" && name != ".DS_Store" {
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

// there is the working file when main lacks it, after checking the index.
func allCommitted(folder string, there []byte) error {
	status := []string{"--no-optional-locks", "status", "--porcelain"}
	paths := []string{"--", ".", ":(exclude).gui2", ":(exclude,glob)**/.DS_Store"}
	ignored := ""
	if there != nil {
		if strings.HasPrefix(principles, string(there)) { // ours, from a try that was cut off
			paths = append(paths, ":(exclude)"+principlesFile)
		} else {
			status = append(status, "--untracked-files=all")
			ignored = "!! " + principlesFile + "\n" // unless status names it; addPrinciples would write over it
		}
	}
	open, err := git(folder, append(status, paths...)...)
	if err != nil {
		return err
	}
	if !strings.Contains(open, principlesFile) {
		open += ignored
	}
	if open != "" {
		return fmt.Errorf("Not committed:\n%sSettle with the user what belongs to the project, and commit it. What does not belong goes into .gitignore or out of the folder.", open)
	}
	return nil
}

// A link inside the project is no more our interrupted write than one leading out.
func unfinished(root *os.Root) ([]byte, error) {
	for _, name := range []string{"docs", principlesFile} {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if name == "docs" && !info.IsDir() || name == principlesFile && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular project file", principlesFile)
		}
	}
	return root.ReadFile(principlesFile)
}

// We stage only after writing the whole file. A prefix cannot account for anything in the index.
func checkIndex(folder string, there []byte) error {
	entry, err := git(folder, "ls-files", "-v", "--stage", "--", principlesFile)
	if err != nil || entry == "" {
		return err
	}
	// H: ordinary tracked file (not skipped or assumed unchanged), 0: no conflict.
	fields := strings.Fields(entry)
	if len(fields) != 5 || entry != "H 100644 "+fields[2]+" 0\t"+principlesFile+"\n" || string(there) != principles {
		return errors.New("not a normal staged addition of the supplied principles")
	}
	staged, err := git(folder, "cat-file", "blob", fields[2])
	if err != nil {
		return err
	}
	if staged != principles {
		return errors.New("the staged file differs from the supplied principles")
	}
	// The bytes alone cannot show an unstaged change of mode.
	if _, err := git(folder, "--no-optional-locks", "diff", "--quiet", "--", principlesFile); err != nil {
		return fmt.Errorf("cannot confirm the working file matches the index: %w", err)
	}
	return nil
}

// Replace a prefix rather than truncating a file another name can lead to.
func writePrinciples(root *os.Root, there []byte) error {
	if string(there) == principles {
		return nil
	}
	if there == nil {
		if err := root.MkdirAll("docs", 0755); err != nil {
			return err
		}
	} else if err := root.Remove(principlesFile); err != nil {
		return err
	}
	file, err := root.OpenFile(principlesFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(principles)
	return errors.Join(err, file.Close())
}

// addPrinciples is the only thing that a new project changes in the person's files.
func addPrinciples(folder string) error {
	head, err := git(folder, "rev-parse", "--revs-only", "HEAD")
	if err != nil {
		return fmt.Errorf("%s: %w", principlesFile, err)
	}
	if head != "" {
		entry, err := git(folder, "ls-tree", "HEAD", "--", principlesFile)
		if err != nil {
			return fmt.Errorf("%s: %w", principlesFile, err)
		}
		if entry != "" {
			return allCommitted(folder, nil)
		}
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	there, err := unfinished(root)
	if err != nil {
		return err
	}
	if err := checkIndex(folder, there); err != nil {
		return fmt.Errorf("%s: %w", principlesFile, err)
	}
	if err := allCommitted(folder, there); err != nil {
		return err
	}
	if err := writePrinciples(root, there); err != nil {
		return err
	}
	if _, err := git(folder, "add", "--force", "--", principlesFile); err != nil {
		return err
	}
	_, err = git(folder, "commit", "--quiet", "--no-gpg-sign", "-m", "The principles, as they come with GUI 2", "--", principlesFile)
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
