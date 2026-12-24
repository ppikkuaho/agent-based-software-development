package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// contents is every file and folder below root.
func contents(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			fmt.Fprintln(h, path)
			return err
		}
		data, err := os.ReadFile(path)
		fmt.Fprintf(h, "%s %x\n", path, sha256.Sum256(data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// People look at a project while another build runs it, and believe what they
// read. So looking leaves everything as it is: the records of an older build,
// the queue, and a project that has no records yet. And a part that cannot be
// read says so, instead of looking like nothing.
func TestStatusOnlyReadsAndNamesWhatItCannotRead(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	p, err := project.Establish(manager, "", filepath.Join(home, "pace"))
	must(err)
	page := func(want, never string) {
		t.Helper()
		before := contents(t, home)
		v, err := settled(p)
		must(err)
		text := strings.Join(strings.Fields(v.page(time.Now())), " ")
		if !strings.Contains(text, want) || strings.Contains(text, never) {
			t.Fatalf("want %q and not %q in\n%s", want, never, text)
		}
		if contents(t, home) != before {
			t.Fatal("reading changed something")
		}
	}
	page("Production has not begun", "PROGRESS")

	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("a tool for runners")
	must(err)
	_, err = s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "x", AuthorizationRef: "y"})
	must(err)
	dir, err := p.ExistingOperations()
	must(err)
	authority, queue := filepath.Join(home, "authority.git"), filepath.Join(home, "queue")
	must(exec.Command("git", "init", "-q", "--bare", authority).Run())
	must(os.Mkdir(queue, 0700))
	settings, err := json.Marshal(map[string]string{"Authority": authority, "QueueState": queue})
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0600))
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	// What a build before this one left.
	_, err = db.Exec(`DROP TABLE assignment_changes; DROP VIEW withdrawn; CREATE VIEW withdrawn AS SELECT ticket FROM tickets; PRAGMA user_version=1`)
	must(err)
	page("Architect Starts when production continues", "could not be read")

	must(os.Remove(queue))
	page("The merge queue could not be read: "+queue+" is missing. Coordinator", "The checks could not be read")
	must(os.WriteFile(filepath.Join(dir, "work.sqlite"), []byte(strings.Repeat("not a database ", 100)), 0600))
	if v, err := settled(p); err == nil {
		t.Fatal("a page without records:", v.page(time.Now()))
	}
}
