package documents_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"core/documents"
	"core/storage"
)

// Nobody overwrites words that he has not seen, and every version stays, also
// after the program has ended and started again. And a project's own text that was the
// same as the program's does not hide the program's later changes, nor is it hidden by the
// text that it was written over, after a way back: nobody would notice either.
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

	const both = "every role" // comes with the program
	newest := func(a *storage.Act, d documents.Door, version int, want string) {
		t.Helper()
		got, _ := d.Read(a, project, both, 0)
		if look, _, _, _ := d.Look(a, project, both); got.Version != version || look != version || got.Text != want {
			t.Errorf("the newest is version %d, for Look %d, %.20q, not %d, %.20q", got.Version, look, got.Text, version, want)
		}
	}
	var program string
	inAct(func(a *storage.Act, d documents.Door) {
		text, _ := d.Read(a, project, both, 0)
		program = text.Text
		for seen, text := range []string{"own", program} {
			if n, err := d.Write(a, project, both, text, "person", seen); n != seen+1 || err != nil {
				t.Fatalf("Write with %d seen gave %d, %v", seen, n, err)
			}
		}
		newest(a, d, 0, program)
	})
	inAct(func(a *storage.Act, d documents.Door) {
		// The program's text cannot change in a test. So the records do: version 2 gets other
		// words, and another text of the program that it was written over.
		last := storage.Of[map[string]any]("documents", "newest")
		lay := func(words string, change map[string]any) {
			storage.Of[documents.Text]("documents", "version").Put(a, fmt.Sprintf("%q %q 2", project, both),
				documents.Text{Text: words, By: "person", Version: 2})
			record, _ := last.Get(a, fmt.Sprintf("%q %q", project, both))
			maps.Copy(record, change)
			last.Put(a, fmt.Sprintf("%q %q", project, both), record)
		}
		// Agents looks every second. A look that changes nothing records nothing: a field that
		// Documents does not know would be gone.
		lay(program, map[string]any{"unknown": "stays"})
		newest(a, d, 0, program)
		if record, _ := last.Get(a, fmt.Sprintf("%q %q", project, both)); record["unknown"] != "stays" {
			t.Errorf("a look that changes nothing has recorded %v", record)
		}
		lay("rule", nil) // the program had the rule too, and somebody has gone back
		newest(a, d, 2, "rule")
		lay(program, map[string]any{"Over": "another"}) // forward again
		newest(a, d, 0, program)
		lay("rule", nil) // a later program
		newest(a, d, 0, program)
		lay("rule", map[string]any{"Over": ""}) // from a version that kept no mark
		newest(a, d, 0, program)
		lay(program, map[string]any{"Over": "another", "Shipped": false}) // forward for the first time
		newest(a, d, 0, program)
		lay("program's before", nil)
		newest(a, d, 0, program)
		if n, err := d.Write(a, project, both, "own again", "person", 0); n != 3 || err != nil {
			t.Errorf("Write over the program's text gave %d, %v, not version 3", n, err)
		}
		newest(a, d, 3, "own again")
		for i, want := range []string{"own", "program's before", "own again"} {
			if got, _ := d.Read(a, project, both, i+1); got.Text != want {
				t.Errorf("version %d is %q, not %q", i+1, got.Text, want)
			}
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
