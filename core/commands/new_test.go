package commands_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"core/agents"
	"core/commands"
	"core/documents"
	"core/number"
	"core/storage"
	"core/tracker"
)

// firstItem writes down whatever the first item of a project is. The first time it
// ends the program, before anything is recorded.
type firstItem struct {
	tracker.Door
	home string
}

func (f firstItem) Open(a *storage.Act, project, by, to, text string, _ tracker.After, _ agents.Effort) (number.N, error) {
	if cut := filepath.Join(f.home, "cut"); !exists(cut) {
		called(cut)
		os.Exit(3)
	}
	said := strings.Join([]string{filepath.Base(project), by, to, text}, "|")
	return a.Number(), os.WriteFile(filepath.Join(f.home, "first"), []byte(said), 0600)
}

func (firstItem) Orders(*storage.Act, string) int { return 8 }

// The person's work is safe when a folder becomes a project: what is not committed
// is named, and the folder stays as it was. A try that was cut off, here before
// anything is recorded, is finished by the same command, with the same commit in the folder and
// in the repository, and nothing is committed twice.
func TestNewProjectKeepsThePersonsWork(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Documents: documents.New(noFolder), Tracker: firstItem{home: home}}
	})
	folder := filepath.Join(t.TempDir(), "mine")
	git := func(words ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", folder, "-c", "user.name=test", "-c", "user.email=test@localhost"}, words...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", words, err, out)
		}
		return string(out)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// stands is every file of the folder, but for Git's, and the last commit.
	stands := func() string {
		t.Helper()
		all := git("rev-parse", "HEAD")
		err := filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
			if err == nil && e.Name() == ".git" {
				return fs.SkipDir
			}
			if err != nil || e.IsDir() {
				return err
			}
			text, err := os.ReadFile(path)
			all += path + ": " + string(text) + "\n"
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	write("kept", "first")
	write(".gitignore", "docs\n")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	p.start(t)

	refused := func(files string) {
		t.Helper()
		before := stands()
		got := receive(t, p.call("wanted", "new", folder))
		if got.exit != 1 || !strings.Contains(got.text, "Not committed:\n"+files+"\nSettle") {
			t.Errorf("not refused with the name of the file: %+v", got)
		}
		if after := stands(); after != before {
			t.Errorf("the folder was\n%s\nand is\n%s", before, after)
		}
	}
	write("kept", "changed")
	write("new", "mine")
	refused(" M kept\n?? new")
	git("add", ".")
	git("commit", "-q", "-m", "second")
	if err := os.Mkdir(filepath.Join(folder, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	write("docs/principles.md", "the person's own, which Git does not name")
	refused("!! docs/principles.md")
	if err := os.Remove(filepath.Join(folder, "docs/principles.md")); err != nil {
		t.Fatal(err)
	}

	cut := p.call("wanted", "new", folder)
	p.running.Wait()
	receive(t, cut)
	p.start(t)
	if got := receive(t, p.call("wanted,\nto the letter\n", "new", folder)); got != (answer{"1: manager\n", 0}) {
		t.Errorf("the second try gave %+v", got)
	}
	if first, err := os.ReadFile(filepath.Join(p.home, "first")); string(first) != "mine.git|person|manager|wanted,\nto the letter" {
		t.Errorf("the first item is %q (%v)", first, err)
	}
	if got, want := git("--git-dir", filepath.Join(p.home, "projects/mine.git"), "rev-parse", "main"), git("rev-parse", "main"); got != want {
		t.Errorf("the repository is at %s, the folder at %s", got, want)
	}
	if got := git("rev-list", "--count", "main") + git("status", "--porcelain") + git("show", "main:kept"); got != "3\nchanged" {
		t.Errorf("the folder has commits, changes and work: %s", got)
	}
	project := filepath.Join(p.home, "projects/mine.git")
	if got := receive(t, p.call("more", "new", folder)); got != (answer{folder + " belongs to the project " + project +
		". Nothing was done, and your text was not handed over. To bring it to the manager, run core open manager in that folder.\n", 1}) {
		t.Errorf("a folder that is a project gave %+v", got)
	}
}
