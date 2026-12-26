package documents_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"core/documents"
	"core/storage"
)

// Nobody overwrites words that he has not seen, and every version stays, also
// after the program has ended and started again.
func TestNoWordsAreLost(t *testing.T) {
	folder := t.TempDir()
	const project, name = "/projects/a.git", "item 1"
	inAct := func(do func(a *storage.Act, d documents.Door)) {
		t.Helper()
		s, err := storage.Open(folder)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		s.Act(func(a *storage.Act) error { do(a, documents.New(nil)); return nil })
	}

	inAct(func(a *storage.Act, d documents.Door) {
		for seen, text := range []string{"first", "second"} {
			if n, err := d.Write(a, project, name, text, "person", seen); n != seen+1 || err != nil {
				t.Fatalf("Write with %d seen gave %d, %v", seen, n, err)
			}
		}
		_, err := d.Write(a, project, name, "unseen", "manager", 1)
		var newer documents.Newer
		if !errors.As(err, &newer) || newer.Text.Text != "second" || newer.Text.Version != 2 {
			t.Errorf("Write with an old version seen gave %v, not the newer text", err)
		}
	})

	inAct(func(a *storage.Act, d documents.Door) {
		for version, want := range []string{"second", "first", "second"} { // 0 is the newest
			got, ok := d.Read(a, project, name, version)
			if !ok || got.Text != want || got.By != "person" || got.At.IsZero() {
				t.Errorf("Read of version %d gave %+v, %v, not %q", version, got, ok, want)
			}
		}
		if got, ok := d.Read(a, project, name, 3); ok {
			t.Errorf("the refused text was recorded: %+v", got)
		}
	})
}

// The person edits the charter as a file and the manager writes it by command, and
// neither goes over words of the other that he has not seen.
func TestTheFileAndTheManagerNeverOverwriteEachOther(t *testing.T) {
	const project = "/projects/a.git"
	folder := t.TempDir()
	file := filepath.Join(folder, ".gui2/charter.md")
	if err := os.Mkdir(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var away error
	d := documents.New(func(string) (string, error) { return folder, away })
	edited := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	edit := func(text string) {
		t.Helper()
		if err := errors.Join(os.WriteFile(file, []byte(text), 0644), os.Chtimes(file, edited, edited)); err != nil {
			t.Fatal(err)
		}
	}
	inFile := func(want string) {
		t.Helper()
		if got, err := os.ReadFile(file); err != nil || string(got) != want {
			t.Errorf("the file has %q, %v, not %q", got, err, want)
		}
	}
	// Each step is an act of its own, and it is recorded also after a refusal.
	look := func(version int, by string) (at time.Time) {
		t.Helper()
		s.Act(func(a *storage.Act) error {
			var got int
			var gotBy string
			var ok bool
			if got, at, gotBy, ok = d.Look(a, project, "charter"); !ok || got != version || gotBy != by {
				t.Errorf("Look gave version %d by %q, %v, not %d by %q", got, gotBy, ok, version, by)
			}
			return nil
		})
		return at
	}
	write := func(text string, seen int) (n int, err error) {
		s.Act(func(a *storage.Act) error {
			n, err = d.Write(a, project, "charter", text, "manager", seen)
			return nil
		})
		return n, err
	}
	refused := func(seen, version int, text string) {
		t.Helper()
		_, err := write("unseen", seen)
		var newer documents.Newer
		if !errors.As(err, &newer) || newer.Text.Version != version || newer.Text.Text != text {
			t.Errorf("Write with %d seen gave %v, not version %d, %q", seen, err, version, text)
		}
		inFile(text)
	}

	edit("person 1")
	refused(0, 1, "person 1") // not the draft that the manager has read
	if at := look(1, ""); !at.Equal(edited) {
		t.Errorf("the edit is of %v, not of the file's time", at)
	}
	edit("person 2")
	refused(1, 2, "person 2")
	edit("person 3") // after the refusal, before the manager writes again
	refused(2, 3, "person 3")

	if n, err := write("manager 4", 3); n != 4 || err != nil {
		t.Fatalf("Write against the newest gave %d, %v", n, err)
	}
	inFile("manager 4")
	look(4, "manager")
	edit("person 5")
	look(5, "") // the manager hears of an edit only from here
	// While the folder is away the records count, and nothing gets newer than its file.
	away = errors.New("the folder is away")
	edit("another's")
	look(5, "")
	if n, err := write("manager 6", 5); n != 0 || !errors.Is(err, away) {
		t.Errorf("Write without the folder gave %d, %v", n, err)
	}
	inFile("another's")
	edit("person 5")
	away = nil
	look(5, "")
	s.Act(func(a *storage.Act) error {
		for i, want := range []string{"person 1", "person 2", "person 3", "manager 4", "person 5"} {
			if got, ok := d.Read(a, project, "charter", i+1); !ok || got.Text != want {
				t.Errorf("version %d is %+v, %v, not %q", i+1, got, ok, want)
			}
		}
		return nil
	})
}
