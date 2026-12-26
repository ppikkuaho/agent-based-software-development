package projects_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"core/projects"
	"core/storage"
)

// world is Projects with real records in a home of its own. Nothing closes them: Close
// waits for the act, and a test of one that never ends could not say so.
type world struct {
	t    *testing.T
	home string
	projects.Door
	store *storage.Store
}

func newWorld(t *testing.T) world {
	home := t.TempDir()
	store, err := storage.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	return world{t, home, projects.New(store), store}
}

func (w world) repository(name string) string { return filepath.Join(w.home, "projects", name+".git") }

// folder makes a new empty folder of that name.
func (w world) folder(name string) string {
	w.t.Helper()
	folder := filepath.Join(w.t.TempDir(), name)
	if err := os.Mkdir(folder, 0700); err != nil {
		w.t.Fatal(err)
	}
	return folder
}

func (w world) write(text string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.home, "projects.json"), []byte(text), 0600); err != nil {
		w.t.Fatal(err)
	}
}

func (w world) read() string {
	w.t.Helper()
	text, err := os.ReadFile(filepath.Join(w.home, "projects.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(text)
}

func nothing(*storage.Act, string) error { return nil }

// A new project costs none of the others anything: their entries stay whole, no
// folder gets the repository of another, and a file that cannot be understood
// stays as it is.
func TestBeginKeepsAllOtherProjects(t *testing.T) {
	w := newWorld(t)
	old, err := json.Marshal(w.repository("old"))
	if err != nil {
		t.Fatal(err)
	}
	entry := `{"folder": "/the/old", "orders": 3, "later": {"a & b": [12345678901234567890]}}`
	w.write(`{` + string(old) + `: ` + entry + `}`)
	folder, begun := w.folder("new"), ""
	if err := w.Begin(folder, func(_ *storage.Act, project string) error { begun = project; return nil }); err != nil || begun != w.repository("new") {
		t.Fatalf("Begin gave %v and began %q", err, begun)
	}
	var got, want map[string]any
	if err := json.Unmarshal([]byte(w.read()), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{`+string(old)+`: `+entry+`}`), &want); err != nil {
		t.Fatal(err)
	}
	want[w.repository("new")] = map[string]any{"folder": folder}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the file has %v, not %v", got, want)
	}
	if project := w.Of(filepath.Join(folder, "below")); project != w.repository("new") {
		t.Errorf("the new folder belongs to %q", project)
	}

	// refused does one Begin that has to fail and to leave the file alone.
	refused := func(why, folder string, first func(*storage.Act, string) error) {
		t.Helper()
		before := w.read()
		if err := w.Begin(folder, first); err == nil {
			t.Errorf("%s: not refused", why)
		}
		if after := w.read(); after != before {
			t.Errorf("%s: the file became %s", why, after)
		}
	}
	// untouched is refused before anything is done in the folder or recorded.
	untouched := func(why, name string) {
		t.Helper()
		folder := w.folder(name)
		refused(why, folder, func(_ *storage.Act, project string) error { t.Errorf("%s was begun", project); return nil })
		if files, err := os.ReadDir(folder); err != nil || len(files) > 0 {
			t.Errorf("%s: the folder has %v (%v)", why, files, err)
		}
	}
	untouched("the name of another folder", "old")
	untouched("the same name on the disk of a Mac", "OLD")
	third := w.folder("third")
	refused("what comes first was not recorded", third, func(*storage.Act, string) error { return errors.New("no") })
	if err := w.Begin(third, func(*storage.Act, string) error { w.write(`{"half`); return nil }); err == nil || w.read() != `{"half` {
		t.Errorf("the file broke while first ran: Begin gave %v, and the file became %s", err, w.read())
	}
	untouched("a file that is cut off", "fourth")
	w.write(`{"/a.git": "/the/folder"}`)
	untouched("an entry that is none", "fourth")
}

// A project and what it begins with come together. While first runs, the folder is
// known already, or the manager would begin without the charter that lies there.
// After an error neither is there, but what somebody has changed by hand
// meanwhile is, and the same call then finishes it.
func TestBeginIsWholeOrNotAtAll(t *testing.T) {
	w := newWorld(t)
	words := storage.Of[string]("test", "words")
	recorded := func() (all []string) {
		w.store.Act(func(a *storage.Act) error { all = words.All(a); return nil })
		return all
	}
	folder, project := w.folder("mine"), w.repository("mine")
	byHand := `{"/another.git": {"folder": "/another", "orders": 2}}`
	first := func(a *storage.Act, got string) error {
		if of, at := w.Of(folder), w.Folder(got); got != project || of != project || at != folder {
			t.Errorf("while first runs for %q, the folder belongs to %q and the project has %q", got, of, at)
		}
		words.Put(a, got, "wanted")
		return nil
	}
	err := w.Begin(folder, func(a *storage.Act, project string) error {
		w.write(byHand)
		return errors.Join(first(a, project), errors.New("no"))
	})
	if err == nil || w.read() != byHand || w.Orders("/another.git") != 2 {
		t.Errorf("Begin gave %v, and the file became %s", err, w.read())
	}
	if of, all := w.Of(folder), recorded(); of != "" || len(all) > 0 {
		t.Errorf("after an error the folder belongs to %q, and recorded is %q", of, all)
	}
	if err := w.Begin(folder, first); err != nil {
		t.Fatal(err)
	}
	if of, all := w.Of(folder), recorded(); of != project || !reflect.DeepEqual(all, []string{"wanted"}) {
		t.Errorf("in the end the folder belongs to %q, and recorded is %q", of, all)
	}
	if err := w.Begin(folder, nothing); err == nil || !strings.Contains(err.Error(), "belongs to the project "+project) {
		t.Errorf("the same folder once more: %v", err)
	}
}

// Two that begin at the same time lose no entry and do not wait for each other for ever.
func TestTwoBeginAtTheSameTime(t *testing.T) {
	w := newWorld(t)
	folders := []string{w.folder("one"), w.folder("two")}
	done := make(chan error, len(folders))
	for _, folder := range folders {
		go func() {
			done <- w.Begin(folder, func(_ *storage.Act, project string) error {
				if at := w.Folder(project); at != folder {
					t.Errorf("%s has the folder %q, not %s", project, at, folder)
				}
				return nil
			})
		}()
	}
	limit := time.After(20 * time.Second)
	for range folders {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-limit:
			t.Fatal("they wait for each other")
		}
	}
	for _, folder := range folders {
		if project := w.Of(folder); project != w.repository(filepath.Base(folder)) {
			t.Errorf("%s belongs to %q", folder, project)
		}
	}
}
