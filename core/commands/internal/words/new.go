package words

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"core/commands/internal/way"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker"
)

// principles is a copy of docs/principles.md, because Go builds in only what lies
// here. A check in project.json compares the two.
//
//go:embed principles.md
var principles string

const principlesFile = "docs/principles.md"

var _ = textCommand("new", func(words []string) bool { return len(words) > 0 },
	"core new [FOLDER]                              makes FOLDER a project; on stdin what the user wants. Without FOLDER: how to begin", newProject)

// newProject is `core new [FOLDER]`. Cut off anywhere before the entry, the same
// command goes through the same steps again. Git is slow, so only the first item
// needs an act.
func newProject(p Parts, r way.Request) way.Answer {
	if len(r.Words) == 1 {
		var how documents.Text
		p.Store.Act(func(a *storage.Act) error { how, _ = p.Documents.Read(a, "", "new project", 0); return nil })
		return way.Answer{Text: how.Text}
	}
	if len(r.Words) > 2 {
		return refused(errForm)
	}
	if err := needText(string(r.In)); err != nil {
		return refused(err)
	}
	folder := filepath.Clean(r.Words[1])
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(r.Dir, folder)
	}
	if project := p.Project(folder); project != "" {
		return refused(fmt.Errorf("%s belongs to the project %s. Nothing was done, and your text was not handed over. To bring it to the manager, run core tell manager in that folder.", folder, project))
	}
	var project string
	err := p.Enter(filepath.Base(folder), folder, func(repository string) error {
		project = repository
		if err := makeReady(folder); err != nil {
			return err
		}
		if err := addPrinciples(folder); err != nil {
			return err
		}
		if _, err := git(folder, "init", "--quiet", "--bare", "-b", "main", repository); err != nil {
			return err
		}
		_, err := git(repository, "fetch", "--quiet", folder, "refs/heads/main:refs/heads/main") // only goes forward
		return err
	})
	if err != nil {
		return refused(fmt.Errorf("%s is no project yet. %w", folder, err))
	}
	var n number.N
	err = p.Store.Act(func(a *storage.Act) (err error) { // whoever calls speaks for the person
		n, err = p.Tracker.Open(a, project, tracker.Person, "manager", string(r.In), tracker.After{})
		return err
	})
	if err != nil {
		return refused(err)
	}
	return way.Answer{Text: fmt.Sprintf("%d: manager\n", n)}
}

// makeReady refuses a folder whose main is not all that belongs to the project.
// One that is empty gets its Git.
func makeReady(folder string) error {
	if _, err := os.Stat(filepath.Join(folder, ".git")); errors.Is(err, fs.ErrNotExist) {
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
		if _, err := git(folder, "init", "--quiet", "-b", "main"); err != nil {
			return err
		}
	}
	branch, err := git(folder, "branch", "--show-current")
	if err != nil {
		return err
	}
	switch branch = strings.TrimSpace(branch); branch {
	case "main":
	case "":
		return errors.New("It is on no branch, and a project begins with main. Settle with the user which commit is right.")
	default:
		return fmt.Errorf("It is on the branch %s, and a project begins with main. Settle with the user which branch is right.", branch)
	}
	short, err := git(folder, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if short == "true\n" { // Git fetches nothing from it, and calls that good
		return errors.New("Its history is cut short, and a project needs all of it: git fetch --unshallow there.")
	}
	status := []string{"status", "--porcelain", "--untracked-files=normal", "--", ".", ":(exclude).gui2", ":(exclude,glob)**/.DS_Store"}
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
