package projects_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"core/projects"
	"core/storage"
)

// world is Projects with real records in a home of its own. Nothing closes them at the
// end: Close waits for the act, and a test of one that never ends could not say so.
type world struct {
	t    *testing.T
	home string
	projects.Door
	store  *storage.Store
	orders numbers
}

// numbers stands in for the Tracker.
type numbers map[string]int

func (n numbers) Orders(_ *storage.Act, project string) int {
	if orders, ok := n[project]; ok {
		return orders
	}
	return 8
}

func (n numbers) SetOrders(_ *storage.Act, project string, orders int) error {
	n[project] = orders
	return nil
}

// newWorld starts with this projects.json; "": there is none.
func newWorld(t *testing.T, file string) *world {
	w := &world{t: t, home: t.TempDir(), orders: numbers{}}
	if file != "" {
		w.write(file)
	}
	w.start()
	return w
}

// start is the program again, on the same home. What it does after its act is done
// when start returns.
func (w *world) start() {
	w.t.Helper()
	if w.store != nil {
		w.store.Close()
	}
	var err error
	if w.store, err = storage.Open(w.home); err != nil {
		w.t.Fatal(err)
	}
	w.Door = projects.New(w.store, func() projects.Orders { return w.orders })
	before, _ := os.Stat(filepath.Join(w.home, "projects.json"))
	w.store.Act(func(a *storage.Act) error { w.Start(a); return nil })
	for range 200 {
		now, err := os.Stat(filepath.Join(w.home, "projects.json"))
		if err == nil && !os.SameFile(before, now) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// stands is what List gives, each with its number.
func (w *world) stands() (all []string) {
	for _, p := range w.List() {
		all = append(all, fmt.Sprintf("%s %s %v %d", p.Name, p.Folder, p.There, w.orders.Orders(nil, p.Name)))
	}
	return all
}

func (w *world) repository(name string) string { return filepath.Join(w.home, "projects", name+".git") }

// folder makes a new empty folder of that name.
func (w *world) folder(name string) string {
	w.t.Helper()
	folder := filepath.Join(w.t.TempDir(), name)
	if err := os.Mkdir(folder, 0700); err != nil {
		w.t.Fatal(err)
	}
	return folder
}

func (w *world) write(text string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.home, "projects.json"), []byte(text), 0600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) read() string {
	w.t.Helper()
	text, err := os.ReadFile(filepath.Join(w.home, "projects.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(text)
}

// has compares the file with what is wanted, whatever the order and the spaces.
func (w *world) has(want string) {
	w.t.Helper()
	var both [2]any
	for i, text := range []string{w.read(), want} {
		read := json.NewDecoder(strings.NewReader(text))
		read.UseNumber()
		if err := read.Decode(&both[i]); err != nil {
			w.t.Fatalf("%s: %v", text, err)
		}
	}
	if !reflect.DeepEqual(both[0], both[1]) {
		w.t.Errorf("the file has %v, not %v", both[0], both[1])
	}
}

func nothing(*storage.Act, string) error { return nil }

// A new project costs none of the others anything: their entries stay whole, no
// folder gets the repository of another, and a file that cannot be understood
// stays as it is.
func TestBeginKeepsAllOtherProjects(t *testing.T) {
	entry := `{"folder": "/the/old", "orders": 3, "later": {"a & b": [12345678901234567890]}}`
	w := newWorld(t, "")
	old, err := json.Marshal(w.repository("old"))
	if err != nil {
		t.Fatal(err)
	}
	w.write(`{` + string(old) + `: ` + entry + `}`)
	w.start()
	folder, begun := w.folder("new"), ""
	if err := w.Begin(folder, func(_ *storage.Act, project string) error { begun = project; return nil }); err != nil || begun != w.repository("new") {
		t.Fatalf("Begin gave %v and began %q", err, begun)
	}
	w.has(`{` + string(old) + `: ` + entry + `, "` + w.repository("new") + `": {"folder": "` + folder + `", "orders": 8}}`)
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
	if err := w.Begin(third, func(*storage.Act, string) error { w.write(`{"half`); return nil }); err != nil || w.read() != `{"half` || w.Of(third) == "" {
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
	w := newWorld(t, "")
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
	if err == nil || w.read() != byHand {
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

// No project is lost between this version and one that reads only the file, there and
// back, nor by a slip in the file: the log says so. What the file has and the records do
// not counts, and what it lacks is written there, as after a kill between the two. The
// folder can be changed there by hand, the number no more.
func TestStartBringsRecordsAndFileTogether(t *testing.T) {
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	here := t.TempDir()
	first := `"/a.git": {"folder": "` + here + `", "orders": 0, "later": 12345678901234567890}`
	w := newWorld(t, `{`+first+`, "/b.git": {"folder": "/away"}, "/none.git": {"orders": 5}, "/empty.git": null}`)
	a, b := "/a.git "+here+" true 0", "/b.git /away false 8"
	step := func(why, log string, want ...string) {
		t.Helper()
		if got := w.stands(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: there is %q, not %q", why, got, want)
		}
		if !strings.Contains(said.String(), log) || log == "" && said.Len() > 0 {
			t.Errorf("%s: the log says %q, not %q", why, said.String(), log)
		}
		said.Reset()
	}
	step("the first start", "", a, b)
	rest := `, "/none.git": {"orders": 5}, "/empty.git": null}`
	w.has(`{` + first + `, "/b.git": {"folder": "/away", "orders": 8}` + rest)

	before := w.read()
	w.start()
	step("a second start", "", a, b)
	if after := w.read(); after != before {
		t.Errorf("a second start made of %s\n%s", before, after)
	}

	w.write(`{` + first + `, "/c.git": {"folder": "/c", "orders": 3}` + rest)
	w.start()
	c := "/c.git /c false 3"
	step("the version before began one, and one is missing", "", a, b, c)
	all := `, "/b.git": {"folder": "/away", "orders": 8}, "/c.git": {"folder": "/c", "orders": 3}` + rest
	w.has(`{` + first + all)

	broken := `{` + first + `}, "/d.git": {"folder": "/d", "orders": 2}}`
	w.write(broken)
	w.start()
	step("a brace too many", "cannot be understood", a, b, c)
	w.UpdateFile()
	step("a brace too many, and a number is set", "cannot be understood", a, b, c)
	if err := w.Begin(w.folder("d"), nothing); err == nil {
		t.Error("a project was begun although the file has a brace too many")
	}
	if text := w.read(); text != broken {
		t.Errorf("a file with a brace too many became %s", text)
	}

	w.write(`{` + first + strings.Replace(all, `"orders": 3`, `"orders": 4`, 1))
	w.start()
	step("a number by hand", "4 builders for /c.git do not count, but the 3", a, b, c)
	w.has(`{` + first + all)

	w.write(`{` + first + strings.Replace(all, "/away", "/moved", 1))
	w.start()
	step("a folder by hand", "/b.git is /moved from now on", a, "/b.git /moved false 8", c)
}

// Two that begin at the same time lose no entry and do not wait for each other for ever.
func TestTwoBeginAtTheSameTime(t *testing.T) {
	w := newWorld(t, "")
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
