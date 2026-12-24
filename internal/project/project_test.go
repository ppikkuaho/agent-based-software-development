package project_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"gui2/internal/project"
)

func establish(t *testing.T) project.Project {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	p, err := project.Establish(project.Session{Home: root, ID: "original"}, "Example", filepath.Join(root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Agents follow the project's docs/principles.md only if it is there, and would not notice that it is missing.
func TestEstablishGivesThePrinciplesUnlessTheProjectHasItsOwn(t *testing.T) {
	p := establish(t)
	ours, err := os.ReadFile("../../docs/principles.md")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(p.Workspace, "docs", "principles.md")
	if text, err := os.ReadFile(file); err != nil || string(text) != string(ours) {
		t.Fatalf("a new project has %q, %v", text, err)
	}
	if err := os.WriteFile(file, []byte("adapted"), 0600); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "own")
	if err := os.MkdirAll(filepath.Join(own, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "docs", "principles.md"), []byte("its own"), 0600); err != nil {
		t.Fatal(err)
	}
	other := project.Session{Home: p.Manager.Home, ID: "other"}
	for _, c := range []struct {
		manager         project.Session
		workspace, text string
	}{{p.Manager, p.Workspace, "adapted"}, {other, own, "its own"}} {
		if _, err := project.Establish(c.manager, "Example", c.workspace); err != nil {
			t.Fatal(err)
		}
		if text, err := os.ReadFile(filepath.Join(c.workspace, "docs", "principles.md")); err != nil || string(text) != c.text {
			t.Errorf("instead of %q there is %q, %v", c.text, text, err)
		}
		if left, _ := os.ReadDir(filepath.Join(c.workspace, "docs")); len(left) != 1 {
			t.Errorf("docs has %v", left)
		}
	}
}

func TestEstablishRepairsGapsButKeepsOriginalManagerAndEdits(t *testing.T) {
	p := establish(t)
	if err := os.WriteFile(p.Records.Charter, []byte("my revision"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p.Records.CurrentWork); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(p.Workspace, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := project.Establish(p.Manager, p.Name, alias); err != nil || got != p {
		t.Fatalf("retry: %+v, %v", got, err)
	}
	if text, err := os.ReadFile(p.Records.CurrentWork); err != nil || len(text) == 0 {
		t.Fatalf("missing draft: %v", err)
	}
	other := project.Session{Home: p.Manager.Home, ID: "newer"}
	if _, err := project.Establish(other, p.Name, alias); err == nil {
		t.Fatal("replaced manager")
	}
	second := filepath.Join(t.TempDir(), "other")
	if _, err := project.Establish(p.Manager, p.Name, second); err == nil {
		t.Fatal("rebound manager")
	}
	if _, err := os.Stat(second); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("touched unrelated workspace: %v", err)
	}
	if got, err := project.Open(alias); err != nil || got != p {
		t.Fatalf("reopen: %+v, %v", got, err)
	}
	if data, err := os.ReadFile(p.Records.Charter); err != nil || string(data) != "my revision" {
		t.Fatalf("lost edit: %q, %v", data, err)
	}
}

// One damaged file in the list must not take the other projects away. Nor may
// setup take it for no project: it could be the one that is asked for.
func TestADamagedEntryHidesNoOtherProject(t *testing.T) {
	p := establish(t)
	list := filepath.Join(filepath.Dir(p.Workspace), ".local", "share", "gui2", "projects")
	if err := os.WriteFile(filepath.Join(list, ".gui2-!.json"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Operations(); err != nil {
		t.Error("its records:", err)
	}
	var found []project.Project
	failed := 0
	for each, err := range project.All() {
		if err != nil {
			failed++
		} else {
			found = append(found, each)
		}
	}
	if len(found) != 1 || found[0] != p || failed != 1 {
		t.Errorf("the list has %+v and %d errors", found, failed)
	}
	other := project.Session{Home: p.Manager.Home, ID: "other"}
	if _, err := project.Establish(other, "Other", filepath.Join(t.TempDir(), "other")); err == nil {
		t.Error("another project was set up although the damaged entry could be it")
	}
}
