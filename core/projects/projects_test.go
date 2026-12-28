package projects_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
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

// begin is Begin for a folder that is not said to be a project of its own.
func (w *world) begin(folder string, first func(*storage.Act, string) error) error {
	_, err := w.Begin(folder, false, first)
	return err
}

// of is Of, and at Folder, for whoever does not ask why there is none.
func (w *world) of(folder string) string { project, _ := w.Of(folder); return project }

func (w *world) at(project string) string { folder, _ := w.Folder(project); return folder }

// stands is what List gives, each with its number.
func (w *world) stands() (all []string) {
	for _, p := range w.List() {
		all = append(all, fmt.Sprintf("%s %s %d", p.Name, p.Folder, w.orders.Orders(nil, p.Name)))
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
	if err := w.begin(folder, func(_ *storage.Act, project string) error { begun = project; return nil }); err != nil || begun != w.repository("new") {
		t.Fatalf("Begin gave %v and began %q", err, begun)
	}
	w.has(`{` + string(old) + `: ` + entry + `, "` + w.repository("new") + `": {"folder": "` + folder + `", "orders": 8}}`)
	if project := w.of(filepath.Join(folder, "below")); project != w.repository("new") {
		t.Errorf("the new folder belongs to %q", project)
	}
	if names := w.Names(); !slices.Equal(names, []string{w.repository("old"), w.repository("new")}) {
		t.Errorf("the names are %q", names)
	}

	// refused does one Begin that has to fail and to leave the file alone.
	refused := func(why, folder string, first func(*storage.Act, string) error) {
		t.Helper()
		before := w.read()
		if err := w.begin(folder, first); err == nil {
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
	if err := w.begin(third, func(*storage.Act, string) error { w.write(`{"half`); return nil }); err != nil || w.read() != `{"half` || w.of(third) == "" {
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
	byHand := `{"` + w.repository("another") + `": {"folder": "` + w.folder("another") + `", "orders": 2}}`
	first := func(a *storage.Act, got string) error {
		if of, at := w.of(folder), w.at(got); got != project || of != project || at != folder {
			t.Errorf("while first runs for %q, the folder belongs to %q and the project has %q", got, of, at)
		}
		words.Put(a, got, "wanted")
		return nil
	}
	err := w.begin(folder, func(a *storage.Act, project string) error {
		w.write(byHand)
		return errors.Join(first(a, project), errors.New("no"))
	})
	if err == nil || w.read() != byHand {
		t.Errorf("Begin gave %v, and the file became %s", err, w.read())
	}
	if of, all := w.of(folder), recorded(); of != "" || len(all) > 0 {
		t.Errorf("after an error the folder belongs to %q, and recorded is %q", of, all)
	}
	if err := w.begin(folder, first); err != nil {
		t.Fatal(err)
	}
	if of, all := w.of(folder), recorded(); of != project || !reflect.DeepEqual(all, []string{"wanted"}) {
		t.Errorf("in the end the folder belongs to %q, and recorded is %q", of, all)
	}
	if err := w.begin(folder, nothing); err == nil || !strings.Contains(err.Error(), "belongs to the project "+project) {
		t.Errorf("the same folder once more: %v", err)
	}

	// Git was cut off as soon as it made its directory. Only an empty one is ours to finish.
	for cut, left := range map[string]string{"empty .git": "", "work alongside .git": "mine", "Git lock": ".git/index.lock"} {
		t.Run(cut, func(t *testing.T) {
			w := newWorld(t, "")
			folder := w.folder("shop")
			if err := os.Mkdir(filepath.Join(folder, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			if left != "" {
				if err := os.WriteFile(filepath.Join(folder, left), []byte("mine"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before, calls := w.files(folder), 0
			err := w.begin(folder, func(*storage.Act, string) error { calls++; return nil })
			if left != "" {
				if err == nil || calls != 0 || !reflect.DeepEqual(before, w.files(folder)) {
					t.Errorf("Begin with %s left: %v, first called %d times", left, err, calls)
				}
				return
			}
			w.start()
			if err != nil || calls != 1 || len(w.Names()) != 1 || w.of(folder) != w.repository("shop") {
				t.Errorf("after git init: %v, first called %d times, projects %v", err, calls, w.List())
			}
		})
	}

	const file = "docs/principles.md"
	full := w.git(folder, "show", "HEAD:"+file)
	prefix := full[:20]
	for _, c := range []struct {
		cut, staged, work string
		resume            bool
	}{
		{"during write", "", prefix, true},
		{"before add", "", full, true},
		{"after add", full, full, true},
		{"staged draft", "my staged draft", prefix, false},
		{"draft under complete write", "mine", full, false},
		{"shorter after add", full, prefix, false},
		{"staged prefix", prefix, prefix, false},
	} {
		t.Run(c.cut, func(t *testing.T) {
			w := newWorld(t, "")
			folder := w.folder("shop")
			w.commit(folder, "kept")
			if err := os.Mkdir(filepath.Join(folder, "docs"), 0700); err != nil {
				t.Fatal(err)
			}
			write := func(text string) {
				if err := os.WriteFile(filepath.Join(folder, file), []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if c.staged != "" {
				write(c.staged)
				w.git(folder, "add", file)
			}
			write(c.work)
			before := w.files(folder)
			err := w.begin(folder, nothing)
			if c.resume {
				if err != nil || w.of(folder) == "" || w.git(folder, "show", "HEAD:"+file) != full || w.git(folder, "status", "--porcelain") != "" {
					t.Errorf("did not finish the principles: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), file) || len(w.Names()) != 0 {
				t.Errorf("Begin gave %v; projects %v", err, w.List())
			}
			if w.git(folder, "show", ":"+file) != c.staged {
				t.Error("Begin replaced the staged text")
			}
			if !reflect.DeepEqual(before, w.files(folder)) {
				t.Error("Begin changed the work file, index or history")
			}
		})
	}

	for _, link := range []struct {
		name          string
		leaf, missing bool
	}{
		{"linked docs", false, false},
		{"linked docs without principles", false, true},
		{"linked principles", true, false},
	} {
		t.Run(link.name, func(t *testing.T) {
			w := newWorld(t, "")
			folder, other := w.folder("shop"), w.folder("other")
			w.commit(folder, "kept")
			path, target := filepath.Join(folder, "docs"), other
			leaf := filepath.Join(other, "principles.md")
			if !link.missing {
				if err := os.WriteFile(leaf, []byte(prefix), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if link.leaf {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				path, target = filepath.Join(folder, file), leaf
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			if !link.leaf {
				w.git(folder, "add", "docs")
				w.git(folder, "commit", "-qm", "link")
			}
			before := w.files(other)
			if err := w.begin(folder, nothing); err == nil || !strings.Contains(err.Error(), file) || len(w.Names()) != 0 {
				t.Errorf("Begin gave %v; projects %v", err, w.List())
			}
			if to, err := os.Readlink(path); err != nil || to != target || !reflect.DeepEqual(before, w.files(other)) {
				t.Error("the link or its target changed")
			}
		})
	}
}

// No project is lost between this version and one that reads only the file, there and
// back, nor by a slip in the file: the log says so. What the file has and the records do
// not counts, and what it lacks is written there, as after a kill between the two. What
// is changed there by hand for a known project does not count.
func TestStartBringsRecordsAndFileTogether(t *testing.T) {
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	here := t.TempDir()
	first := `"/a.git": {"folder": "` + here + `", "orders": 0, "later": 12345678901234567890}`
	w := newWorld(t, `{`+first+`, "/b.git": {"folder": "/away"}, "/none.git": {"orders": 5}, "/empty.git": null}`)
	a, b := "/a.git "+here+" 0", "/b.git /away 8"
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
	step("the first start", "/b.git has no folder now: /away is not there now", a, b)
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
	c := "/c.git /c 3"
	step("the version before began one, and one is missing", "/c.git has no folder now", a, b, c)
	all := `, "/b.git": {"folder": "/away", "orders": 8}, "/c.git": {"folder": "/c", "orders": 3}` + rest
	w.has(`{` + first + all)

	broken := `{` + first + `}, "/d.git": {"folder": "/d", "orders": 2}}`
	w.write(broken)
	w.start()
	step("a brace too many", "cannot be understood", a, b, c)
	w.UpdateFile()
	step("a brace too many, and a number is set", "cannot be understood", a, b, c)
	if err := w.begin(w.folder("d"), nothing); err == nil {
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
	step("a folder by hand", "the folder /moved for /b.git does not count, but /away in the records; core projects move", a, b, c)
	w.has(`{` + first + all)

	w.orders["/c.git"] = 0
	w.UpdateFile()
	w.has(`{` + first + strings.Replace(all, `"orders": 3`, `"orders": 0`, 1))
}

// Protects the user's pages: the box opens them for writing, and a trial must not get them.
func TestPagesOfATrialStayInItsHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	for home, want := range map[string]string{
		filepath.Join(user, ".local/share/gui2/core"): filepath.Join(user, "Documents/artifacts/shop"),
		filepath.Join(user, "trial"):                  filepath.Join(user, "trial/projects/pages/shop"),
	} {
		store, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		if got := projects.New(store, nil).Pages(filepath.Join(home, "projects/shop.git")); got != want {
			t.Errorf("in the home %s the pages lie in %s, not %s", home, got, want)
		}
		store.Close()
	}
}

// Two that begin at the same time lose no entry and do not wait for each other for ever.
func TestTwoBeginAtTheSameTime(t *testing.T) {
	w := newWorld(t, "")
	folders := []string{w.folder("one"), w.folder("two")}
	done := make(chan error, len(folders))
	for _, folder := range folders {
		go func() {
			done <- w.begin(folder, func(_ *storage.Act, project string) error {
				if at := w.at(project); at != folder {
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
		if project := w.of(folder); project != w.repository(filepath.Base(folder)) {
			t.Errorf("%s belongs to %q", folder, project)
		}
	}
}

// git runs one command of Git in folder. After a commit Git would go on in the background and
// change its files while a test compares them.
func (w *world) git(folder string, words ...string) string {
	w.t.Helper()
	return w.run(folder, "git", append([]string{"-c", "maintenance.auto=false", "-c", "user.name=t", "-c", "user.email=t@localhost"}, words...)...)
}

func (w *world) run(folder, program string, words ...string) string {
	w.t.Helper()
	cmd := exec.Command(program, words...)
	cmd.Dir = folder
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("%s %v in %s: %v\n%s", program, words, folder, err, out)
	}
	return string(out)
}

// commit puts a new file into folder, which gets its Git if it has none.
func (w *world) commit(folder, file string) {
	w.t.Helper()
	w.git(folder, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(folder, file), []byte(folder), 0600); err != nil {
		w.t.Fatal(err)
	}
	w.git(folder, "add", file)
	w.git(folder, "commit", "-qm", file)
}

// clone makes one of folder, of that name.
func (w *world) clone(folder, name string) string {
	w.t.Helper()
	to := w.folder(name)
	w.git(to, "clone", "-q", folder, ".")
	return to
}

func (w *world) move(from, to string) {
	w.t.Helper()
	if err := os.Rename(from, to); err != nil {
		w.t.Fatal(err)
	}
}

// files is every file of folder, those of its Git too.
func (w *world) files(folder string) map[string]string {
	w.t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		all[path] = string(text)
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return all
}

// shop is a world with a project of that name, begun from a template.
func shop(t *testing.T) (w *world, template, folder, project string) {
	w = newWorld(t, "")
	template = w.folder("template")
	w.commit(template, "template")
	folder = w.clone(template, "shop")
	w.commit(folder, "shop")
	if akin, err := w.Begin(folder, false, nothing); err != nil || len(akin) > 0 {
		t.Fatalf("Begin gave %v, %v", akin, err)
	}
	return w, template, folder, w.repository("shop")
}

// Nobody writes into the wrong project: only the recorded place and the mark together are
// one. What has its history is a project of its own while the project's folder is there.
// While that is away nothing is decided until somebody says which it is, and both ways
// then lead on.
func TestPlaceAndMarkTogetherAreTheProject(t *testing.T) {
	copied := func(w *world, folder string) string {
		to := filepath.Join(w.t.TempDir(), "copy")
		w.run(filepath.Dir(to), "cp", "-Rp", folder, to)
		return to
	}
	for kind, make := range map[string]func(w *world, template, folder string) string{
		"a clone": func(w *world, _, folder string) string { return w.clone(folder, "clone") },
		"a copy":  func(w *world, _, folder string) string { return copied(w, folder) },
		"a fork": func(w *world, _, folder string) string {
			fork := w.clone(folder, "fork")
			w.commit(fork, "own")
			return fork
		},
		"the same template": func(w *world, template, _ string) string {
			other := w.clone(template, "other")
			w.commit(other, "own")
			return other
		},
	} {
		t.Run(kind+", the own folder there", func(t *testing.T) {
			t.Parallel()
			w, template, folder, project := shop(t)
			other := make(w, template, folder)
			akin, err := w.Begin(other, false, nothing)
			if err != nil || len(akin) != 1 || akin[0] != (projects.Project{Name: project, Folder: folder}) {
				t.Fatalf("Begin gave %v, %v", akin, err)
			}
			if own := w.repository(filepath.Base(other)); w.of(other) != own || w.at(own) != other || w.of(folder) != project || w.at(project) != folder {
				t.Errorf("the folders belong to %q and %q", w.of(other), w.of(folder))
			}
			if err := w.Move(project, other); err == nil || !strings.Contains(err.Error(), "is the folder of the project "+w.repository(filepath.Base(other))) {
				t.Errorf("Move to the folder of another project: %v", err)
			}
		})
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the own folder away, own: %v", kind, own), func(t *testing.T) {
				t.Parallel()
				w, template, folder, project := shop(t)
				other := make(w, template, folder)
				w.move(folder, folder+" away")
				before := w.files(other)
				err := w.begin(other, nothing)
				for _, part := range []string{"Ask the user", "core projects move '" + project + "' '" + other + "'", "core new '" + other + "' own"} {
					if err == nil || !strings.Contains(err.Error(), part) {
						t.Errorf("without %q: %v", part, err)
					}
				}
				if after := w.files(other); !reflect.DeepEqual(after, before) || w.of(other) != "" || len(w.List()) != 1 {
					t.Errorf("after the refusal the folder belongs to %q, and the projects are %v", w.of(other), w.List())
				}
				if own {
					if _, err := w.Begin(other, true, nothing); err != nil {
						t.Fatal(err)
					}
				} else if err := w.Move(project, other); err != nil {
					t.Fatal(err)
				}
				w.start()
				w.move(folder+" away", folder)
				want := []string{project, w.repository(filepath.Base(other)), folder}
				if !own {
					want = []string{"", project, other}
				}
				if got := []string{w.of(folder), w.of(other), w.at(project)}; !reflect.DeepEqual(got, want) {
					t.Errorf("in the end the old place, the other folder and the project have %q, not %q", got, want)
				}
				if !strings.Contains(w.read(), `"folder": "`+want[2]+`"`) {
					t.Errorf("a version before finds %s", w.read())
				}
			})
		}
	}

	t.Run("copy of a linked worktree", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "")
		base, one, project := w.folder("base"), w.folder("one"), w.repository("one")
		w.commit(base, "kept")
		w.git(base, "switch", "-qc", "other")
		w.git(base, "worktree", "add", "-q", one, "main")
		if err := w.begin(one, nothing); err != nil {
			t.Fatal(err)
		}
		two := copied(w, one)
		private := strings.TrimSpace(w.git(one, "rev-parse", "--absolute-git-dir"))
		before := w.files(private)
		for _, own := range []bool{false, true} {
			if own { // the same private Git by another path
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(private, alias); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(two, ".git"), []byte("gitdir: "+alias+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := w.Begin(two, own, nothing); err == nil || !strings.Contains(err.Error(), project) {
				t.Errorf("own %v: Begin gave %v", own, err)
			}
			w.start()
			if len(w.Names()) != 1 || w.of(two) != "" || w.at(project) != one || !reflect.DeepEqual(before, w.files(private)) {
				t.Fatalf("own %v: shared Git changed or wrong projects: %v", own, w.List())
			}
		}
		other := w.folder("other")
		w.git(base, "worktree", "add", "-qf", other, "main")
		if err := w.begin(other, nothing); err != nil || w.of(other) != w.repository("other") || w.at(project) != one {
			t.Errorf("distinct worktrees: %v, %v", err, w.List())
		}
	})

	t.Run("move with the right mark", func(t *testing.T) {
		t.Parallel()
		w, _, folder, project := shop(t)
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(project, alias); err != nil {
			t.Fatal(err)
		}
		mark := filepath.Join(folder, ".git/gui2-project")
		for _, name := range []string{project, alias} {
			if err := os.WriteFile(mark, []byte(name+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			then := time.Unix(1000000000, 0)
			if err := os.Chtimes(mark, then, then); err != nil {
				t.Fatal(err)
			}
			if err := w.Move(project, folder); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(mark); err != nil || !info.ModTime().Equal(then) {
				t.Errorf("Move rewrote the mark %s: %v", name, err)
			}
		}
	})

	t.Run("restore at a place two projects have recorded", func(t *testing.T) {
		t.Parallel()
		w, _, folder, project := shop(t)
		place, newer := w.clone(folder, "newer"), w.repository("newer")
		if err := w.Move(project, place); err != nil {
			t.Fatal(err)
		}
		w.move(place, place+" old")
		w.run(folder, "mkdir", place)
		w.commit(place, "unrelated")
		if err := w.begin(place, nothing); err != nil {
			t.Fatal(err)
		}
		if err := w.Move(project, copied(w, place)); err == nil || !strings.Contains(err.Error(), newer) {
			t.Errorf("another project's mark in a copy: %v", err)
		}
		w.move(place, place+" away")
		w.git(folder, "clone", "-q", place+" away", place)
		if err := w.Move(newer, place); err != nil {
			t.Fatal(err)
		}
		w.start()
		if w.of(place) != newer || w.at(newer) != place || w.at(project) != "" || len(w.Names()) != 2 {
			t.Errorf("after restore: %v", w.List())
		}
	})

	t.Run("moved", func(t *testing.T) {
		t.Parallel()
		w, _, folder, project := shop(t)
		moved := filepath.Join(t.TempDir(), "shop")
		lost := func(want string) {
			t.Helper()
			if of, err := w.Of(moved); of != "" || err == nil || err.Error() != want {
				t.Errorf("%s belongs to %q, %v, not: %s", moved, of, err, want)
			}
		}
		lost(moved + " belongs to no project.")
		w.move(folder, moved)
		lost(moved + " belongs to no project.\nThe project " + project + " has no folder now: " + folder + " is not there now. " +
			"If this is it, moved, which the user knows: core projects move '" + project + "' '" + moved + "'\nIf not, it belongs to none.")
		if err := w.begin(moved, nothing); err == nil || !strings.Contains(err.Error(), "core projects move") || !strings.Contains(err.Error(), "Give the new folder another name") {
			t.Errorf("Begin gave %v", err)
		}
		if err := w.Move(project, moved); err != nil || w.at(project) != moved || w.of(folder) != "" {
			t.Errorf("Move gave %v, and the project has %q", err, w.at(project))
		}
	})

	t.Run("through a link", func(t *testing.T) {
		t.Parallel()
		w, _, folder, project := shop(t)
		below := filepath.Join(folder, "below")
		if err := os.Mkdir(below, 0700); err != nil {
			t.Fatal(err)
		}
		for name, to := range map[string]string{"alias": folder, "alias below": below} {
			link := filepath.Join(t.TempDir(), name)
			if err := os.Symlink(to, link); err != nil {
				t.Fatal(err)
			}
			if of, err := w.Of(link); of != project {
				t.Errorf("%s belongs to %q, %v", name, of, err)
			}
			if err := w.begin(link, nothing); err == nil || !strings.Contains(err.Error(), "belongs to the project "+project) {
				t.Errorf("%s: Begin gave %v", name, err)
			}
			if at, err := w.Folder(project); at != folder || len(w.List()) != 1 {
				t.Errorf("%s: the project has the folder %q, %v, and the projects are %v", name, at, err, w.List())
			}
		}
	})

	t.Run("another at the place", func(t *testing.T) {
		t.Parallel()
		w, _, folder, project := shop(t)
		clone := w.clone(folder, "clone")
		w.move(folder, folder+" away")
		none := func(what string) {
			t.Helper()
			for _, at := range []string{folder, filepath.Join(folder, "below")} {
				if of, err := w.Of(at); of != "" || err == nil || !strings.Contains(err.Error(), "core projects move") {
					t.Errorf("%s: %s belongs to %q, %v", what, at, of, err)
				}
			}
			if at, err := w.Folder(project); at != "" || err == nil {
				t.Errorf("%s: the project has the folder %q, %v", what, at, err)
			}
		}
		none("away")
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		none("without Git")
		w.commit(folder, "theirs")
		before := w.files(folder)
		none("another repository")
		if err := w.Move(project, folder); err == nil || !strings.Contains(err.Error(), "does not have the history") {
			t.Errorf("Move to another repository: %v", err)
		}
		w.start()
		none("another repository after a start")
		if after := w.files(folder); !reflect.DeepEqual(after, before) {
			t.Error("another repository has changed")
		}
		w.move(folder, folder+" theirs")
		w.move(clone, folder)
		w.start()
		none("a clone")
		if err := w.Move(project, folder); err != nil || w.of(folder) != project {
			t.Errorf("Move to its own place gave %v, and the folder belongs to %q", err, w.of(folder))
		}
	})
}

// The first start after a version without marks takes no folder for the project's that
// cannot be it, and decides once: what comes to the place later needs a word of the user.
func TestFirstStartMarksOnlyWhatCanBeTheProject(t *testing.T) {
	for name, c := range map[string]struct {
		lies  func(w *world, own, folder string) // what lies at the place then
		marks bool
	}{
		"its own": {func(w *world, own, folder string) { w.move(own, folder) }, true},
		"another, into which a version before has fetched main": {func(w *world, own, folder string) {
			w.run("/", "mkdir", folder)
			w.commit(folder, "theirs")
			w.git(folder, "branch", "-m", "theirs")
			w.git(folder, "fetch", "-q", own, "main:main")
		}, false},
		"the mark of another home": {func(w *world, own, folder string) {
			w.move(own, folder)
			w.run(folder, "sh", "-c", "echo /another/shop.git > .git/gui2-project")
		}, false},
		"nothing": {func(*world, string, string) {}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var said bytes.Buffer
			log.SetOutput(&said)
			defer log.SetOutput(os.Stderr)
			w := newWorld(t, "")
			own, folder, project := w.folder("own"), filepath.Join(t.TempDir(), "shop"), w.repository("shop")
			w.commit(own, "shop")
			w.git(own, "clone", "-q", "--bare", own, project)
			spare := w.clone(own, "spare")
			c.lies(w, own, folder)
			before := map[string]string{}
			if name != "nothing" {
				before = w.files(folder)
			}
			w.write(`{"` + project + `": {"folder": "` + folder + `"}}`)
			w.start()
			if marked := w.of(folder) == project; marked != c.marks || marked == strings.Contains(said.String(), project+" has no folder now: "+folder) {
				t.Fatalf("marked: %v, and the log says %q", marked, said.String())
			}
			if c.marks {
				return
			}
			if name != "nothing" {
				if after := w.files(folder); !reflect.DeepEqual(after, before) {
					t.Error("the folder has changed")
				}
				w.move(folder, folder+" away")
			}
			w.move(spare, folder)
			w.start()
			if of := w.of(folder); of != "" {
				t.Errorf("a clone that came later belongs to %q", of)
			}
		})
	}
}
