package documents_test

import (
	"errors"
	"testing"

	"core/documents"
	"core/storage"
)

// Nobody overwrites words that he has not seen, and every version stays, also
// after the program has ended and started again.
func TestNoWordsAreLost(t *testing.T) {
	folder := t.TempDir()
	const project, name = "/projects/a.git", "charter"
	inAct := func(do func(a *storage.Act, d documents.Door)) {
		t.Helper()
		s, err := storage.Open(folder)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		s.Act(func(a *storage.Act) error { do(a, documents.New(s, nil)); return nil })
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
