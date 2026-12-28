// Package storage sees to it that nothing gets lost. Every part keeps its
// records and its files here, and no part sees another's.
//
// A database that cannot be read or written ends the program, so reading and
// recording return no errors.
package storage

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"

	_ "github.com/mattn/go-sqlite3"

	"core/number"
)

// Store is the records and files of the whole program.
type Store struct {
	folder string
	lock   *os.File // held from Open to Close, against a second program
	db     *sql.DB
	acting sync.Mutex // one act at a time
	lists  []*list    // nil while an act has them
}

// Act is recorded whole or not at all, and there is one at a time. Every
// operation of a part belongs to one. Nothing slow happens inside it: Git, other
// machines and programs come in After.
type Act struct {
	tx     *sql.Tx
	afters []func()
	lists  []*list
}

// Records is one drawer of one part, with values of one type.
type Records[T any] struct{ drawer }

// drawer is what two Records of the same name share, whatever their types are.
type drawer struct{ part, kind string }

// Selection is the values of a drawer that fulfil a condition.
type Selection[T any] struct {
	records Records[T]
	fits    func(value T) bool
}

// list has the ids of the records that a Selection gives, the oldest first.
type list struct {
	of   any // the *Selection
	from drawer
	fits func(text string) bool
	ids  []int64
}

// numbers is Storage's own drawer, with the last number that was given.
var numbers = Of[number.N]("storage", "number")

const lastNumber = "last"

// Open opens the records in folder. It waits until the program that had them
// before has ended, so two programs never share them.
func Open(folder string) (*Store, error) {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return nil, fmt.Errorf("storage: make the folder: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(folder, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("storage: open the lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, errors.Join(fmt.Errorf("storage: wait for the lock: %w", err), lock.Close())
	}
	db, err := openDatabase(filepath.Join(folder, "records.db"))
	if err != nil {
		return nil, errors.Join(fmt.Errorf("storage: open the records: %w", err), lock.Close())
	}
	return &Store{folder: folder, lock: lock, db: db}, nil
}

// openDatabase asks for wal, so that somebody can look into the records while the
// program runs, and for FULL, because go-sqlite3 otherwise takes NORMAL with wal:
// an act whose After has run could then be gone after a crash of the system.
func openDatabase(path string) (*sql.DB, error) {
	name := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_journal_mode=wal&_synchronous=FULL"}
	db, err := sql.Open("sqlite3", name.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// A record keeps its id when its value changes, so the ids are the order of age.
	_, err = db.Exec(`create table if not exists record (
		id integer primary key, part text, kind text, key text, value text,
		unique (part, kind, key))`)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// Act runs do as one act. If do returns an error, nothing is recorded, no After
// runs, and the caller gets the error. Inside an act nobody begins another one:
// it would wait for itself for ever.
func (s *Store) Act(do func(a *Act) error) error {
	a := &Act{}
	if err := s.record(a, do); err != nil {
		return err
	}
	for _, after := range a.afters {
		go after()
	}
	return nil
}

// record gives the lock back also when do panics. Otherwise a Close on the way
// out would wait for it, and the program would hang instead of ending.
func (s *Store) record(a *Act, do func(a *Act) error) error {
	s.acting.Lock()
	defer s.acting.Unlock()
	tx, err := s.db.Begin()
	must(err, "begin an act")
	defer tx.Rollback() // does nothing once the act is recorded
	a.tx = tx
	// An act that is not recorded keeps the lists, and what it did to them goes with it.
	a.lists, s.lists = s.lists, nil
	if err := do(a); err != nil {
		return err
	}
	must(tx.Commit(), "record an act")
	s.lists = a.lists
	return nil
}

// Folder is the part's own place for files, made if it is missing. No other part
// uses it.
func (s *Store) Folder(part string) string {
	folder := filepath.Join(s.folder, part)
	must(os.MkdirAll(folder, 0700), "make the folder of "+part)
	return folder
}

// Replace puts text at path in one step after syncing it to disk, with mode as
// for a new file (before umask). On error path stays as it was. The caller
// reserves path + ".new" for Replace and has only one writer at a time.
func Replace(path, text string, mode fs.FileMode) error {
	beside := path + ".new"
	// Unlink leaves a folder alone and lets no old rights carry over.
	if err := syscall.Unlink(beside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &os.PathError{Op: "unlink", Path: beside, Err: err}
	}
	file, err := os.OpenFile(beside, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(beside, path)
}

// Copy makes a home in the new folder to, while work goes on: everything but
// sockets, Git locks in projects and clones, what lies in a folder cache directly in a
// part's folder, and the files of folders that Git can lay out again from the copy.
// Their names are in .git/left-out of each folder, and keep.sh says how they come
// back. There to may lie, or outside the home. After an error what is in to is no copy.
func (s *Store) Copy(to string) error {
	if err := os.Mkdir(to, 0700); err != nil {
		return fmt.Errorf("storage: make the folder of the copy: %w", err)
	}
	// The records first: what they name is in the files by then.
	if err := s.CopyRecords(filepath.Join(to, "records.db")); err != nil {
		return err
	}
	objects, err := s.copyFolder(".", to)
	// Last, or a branch in the copy could name a commit that is not in it. ReadDir
	// puts machines before projects, so the clones come before their lenders.
	for _, path := range objects {
		err = errors.Join(err, s.copyFiles(path, to))
	}
	if err != nil {
		return fmt.Errorf("storage: copy the files: %w", err)
	}
	// A root removes nothing outside it, whatever links agents have made.
	root, err := os.OpenRoot(to)
	if err != nil {
		return fmt.Errorf("storage: open the copy: %w", err)
	}
	defer root.Close()
	repositories, err := fs.Glob(root.FS(), folders+"/.git")
	if err != nil {
		return fmt.Errorf("storage: find the folders in the copy: %w", err)
	}
	for _, r := range repositories {
		// A copy that is too large is better than none.
		if err := s.leaveOut(root, filepath.Dir(r)); err != nil {
			log.Printf("storage: %s is copied whole: %v", filepath.Dir(r), err)
		}
	}
	return nil
}

// folders are those that Machines makes for agents.
const folders = "machines/folders/*/*"

// objectsOf is where the objects of the repositories lie: of the folders, and of the
// projects, from which the folders borrow.
var objectsOf = []string{folders + "/.git/objects", "projects/*/objects"}

// harmless are the settings of a folder with which Git starts no program and lays
// files out as they are recorded, in the folder itself.
var harmless = regexp.MustCompile(`^(core\.(repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode)` +
	`|remote\.[^.]+\.(url|fetch|pushurl)|branch\..+|user\.(name|email))$`)

// leaveOut removes from folder in the copy what Git can lay out again, and writes
// the names into .git/left-out.
func (s *Store) leaveOut(root *os.Root, folder string) error {
	path := filepath.Join(root.Name(), folder)
	settings, err := git("", "config", "--file", filepath.Join(path, ".git/config"), "--list", "--name-only", "-z")
	if err != nil {
		return err
	}
	for _, name := range settings {
		if !harmless.MatchString(name) {
			return fmt.Errorf("it has the setting %s", name)
		}
	}
	borrows, err := root.ReadFile(filepath.Join(folder, ".git/objects/info/alternates"))
	if err != nil {
		return err
	}
	lender, _ := filepath.Rel(s.folder, strings.TrimSpace(string(borrows)))
	if is, _ := filepath.Match(objectsOf[1], lender); !is {
		return fmt.Errorf("it borrows from %q, which is no project", borrows)
	}
	known, err := git("", "-C", path, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}

	// Git shows what it can do: it lays the files out elsewhere, with only the objects that the project has in the copy.
	laid, err := os.MkdirTemp("", "core-laid-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(laid)
	// It goes on after a file that it cannot lay out, such as one that only the folder has, and that one stays.
	_, failed := git(filepath.Join(root.Name(), lender), "-C", path, "checkout-index", "--all", "--prefix="+laid+"/")
	var out []string
	// The walk goes through no link, as a name from Git could.
	err = filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// H is what Git looks after. What an agent has marked otherwise stays.
		name := strings.TrimPrefix(file, path+"/")
		if slices.Contains(known, "H "+name) && same(file, filepath.Join(laid, name)) {
			out = append(out, name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return failed
	}
	// The list comes first, so that nothing is gone that is not in it. One that is there
	// already names files that have not come back yet, and stays.
	list, err := root.OpenFile(filepath.Join(folder, ".git/left-out"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = list.WriteString(strings.Join(out, "\x00"))
	if err := errors.Join(err, list.Close()); err != nil {
		return err
	}
	for _, name := range out {
		if err := root.Remove(filepath.Join(folder, name)); err != nil {
			return err
		}
	}
	return nil
}

// same says whether two files, or two links, are the same in all that Git records.
func same(one, other string) bool {
	a, err := os.Lstat(one)
	b, err2 := os.Lstat(other)
	if err != nil || err2 != nil || a.Mode().Type() != b.Mode().Type() || a.Mode()&0100 != b.Mode()&0100 {
		return false
	}
	read := os.ReadFile
	if a.Mode().Type() == fs.ModeSymlink {
		read = func(path string) ([]byte, error) { to, err := os.Readlink(path); return []byte(to), err }
	}
	x, err := read(one)
	y, err2 := read(other)
	return err == nil && err2 == nil && bytes.Equal(x, y)
}

// git runs one command that changes no repository, and gives the names that it
// lists. With objects it takes the objects from there and not from the repository.
func git(objects string, args ...string) ([]string, error) {
	cmd := exec.Command("git", args...)
	if objects != "" {
		cmd.Env = append(os.Environ(), "GIT_OBJECT_DIRECTORY="+objects)
	}
	var words bytes.Buffer
	cmd.Stderr = &words
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, words.Bytes())
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// towards says whether path leads to objects, and whether it is there.
func towards(path string) (on, there bool) {
	for _, place := range objectsOf {
		parts, deep := strings.Split(place, "/"), strings.Count(path, "/")+1
		if is, _ := filepath.Match(strings.Join(parts[:min(deep, len(parts))], "/"), path); is {
			return true, deep == len(parts)
		}
	}
	return false, false
}

// copyFolder copies what is in folder, a path in the home, but gives back the
// objects of repositories, which come last.
func (s *Store) copyFolder(folder, to string) (objects []string, err error) {
	entries, err := os.ReadDir(filepath.Join(s.folder, folder))
	if errors.Is(err, fs.ErrNotExist) { // The folder went away before its turn.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, repository := towards(filepath.Join(folder, "objects"))
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		on, there := towards(path)
		switch parent := filepath.Dir(folder); {
		case slices.Contains([]string{"records.db", "records.db-wal", "records.db-shm", "lock"}, path):
		case folder != "." && parent == "." && e.Name() == "cache" && e.IsDir():
		case repository && strings.HasSuffix(e.Name(), ".lock"): // No Git is at work in the copy.
		case repository && e.Name() == "packed-refs": // Look again after refs.
		case there:
			objects = append(objects, path)
		case e.IsDir() && (folder == "." || on):
			if err := os.Mkdir(filepath.Join(to, path), 0700); err != nil {
				return nil, err
			}
			more, err := s.copyFolder(path, to)
			if err != nil {
				return nil, err
			}
			objects = append(objects, more...)
		default:
			if err := s.copyFiles(path, to); err != nil {
				return nil, err
			}
		}
	}
	if repository {
		// Git publishes packed-refs before removing the loose branches from refs.
		// On the first packing the name may not have been there at ReadDir.
		if err := s.copyFiles(filepath.Join(folder, "packed-refs"), to); err != nil {
			return nil, err
		}
		if err := clearRefLocks(filepath.Join(to, folder, "refs")); err != nil {
			return nil, err
		}
	}
	return objects, nil
}

// clearRefLocks removes the locks that came with refs in the copy. WalkDir
// follows no links, not even if refs itself is a link back into the home.
func clearRefLocks(refs string) error {
	return filepath.WalkDir(refs, func(path string, d fs.DirEntry, err error) error {
		if path == refs && errors.Is(err, fs.ErrNotExist) { // Nothing was copied.
			return nil
		}
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".lock") {
			return err
		}
		return os.Remove(path)
	})
}

// copyFiles copies path, a file or a folder of the home, to the same path in to.
// Clones take no space; only the cp of macOS makes them with -c. It goes on after
// a file that has gone away or is a socket, and only its words tell this from a failure.
func (s *Store) copyFiles(path, to string) error {
	how := "-Rp"
	if runtime.GOOS == "darwin" {
		how = "-cRp"
	}
	cmd := exec.Command("cp", how, filepath.Join(s.folder, path), filepath.Join(to, path))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	words, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	for _, line := range strings.Split(strings.TrimSpace(string(words)), "\n") {
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 ||
			!strings.HasSuffix(line, ": No such file or directory") && !strings.HasSuffix(line, " is a socket (not copied).") {
			return fmt.Errorf("cp %s: %w: %s", path, err, line)
		}
	}
	return nil
}

// CopyRecords writes the records alone to the new file to, while work goes on. After
// an error, or if the program ends meanwhile, what is in to is no copy.
//
// The copy counts on 100,000 further. Otherwise it would give numbers again that
// were given after it was made, and whose files are still there.
func (s *Store) CopyRecords(to string) error {
	// A connection of its own, so that no act waits.
	db, err := openDatabase(filepath.Join(s.folder, "records.db"))
	if err != nil {
		return fmt.Errorf("storage: open the records to copy them: %w", err)
	}
	_, err = db.Exec("vacuum into ?", to)
	if err := errors.Join(err, db.Close()); err != nil {
		return fmt.Errorf("storage: copy the records: %w", err)
	}
	if db, err = openDatabase(to); err != nil {
		return fmt.Errorf("storage: open the copy of the records: %w", err)
	}
	_, err = db.Exec(`insert into record (part, kind, key, value) values (?, ?, ?, 100000)
		on conflict (part, kind, key) do update set value = value + excluded.value`,
		numbers.part, numbers.kind, lastNumber)
	if err := errors.Join(err, db.Close()); err != nil {
		return fmt.Errorf("storage: raise the number in the copy: %w", err)
	}
	return nil
}

// Close is the end of the program. It waits for the act that is going on; then the
// next program may open the records.
func (s *Store) Close() {
	s.acting.Lock()
	defer s.acting.Unlock()
	must(s.db.Close(), "close the records")
	must(s.lock.Close(), "give back the lock")
}

// Number gives the next number. None is given twice, also after a restart.
func (a *Act) Number() number.N {
	last, _ := numbers.Get(a, lastNumber)
	numbers.Put(a, lastNumber, last+1)
	return last + 1
}

// After has do run once the act is recorded, and not at all if it is not. do
// may be slow, and may begin an act of its own. The order of several is not
// promised. If the program ends before it, do never runs, although the act is
// recorded; the part makes up for that in its Start.
func (a *Act) After(do func()) { a.afters = append(a.afters, do) }

// Of is the drawer of a part for one kind of record. A value is kept as JSON, so
// a new field needs no conversion: it is empty in an old record.
func Of[T any](part, kind string) Records[T] { return Records[T]{drawer{part, kind}} }

// Get is the value recorded under key, and whether there is one.
func (r Records[T]) Get(a *Act, key any) (T, bool) {
	var text string
	err := a.tx.QueryRow("select value from record where part = ? and kind = ? and key = ?",
		r.part, r.kind, fmt.Sprint(key)).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		var none T
		return none, false
	}
	must(err, "read "+r.name())
	return r.value(text), true
}

// Put records value under key, in place of the one that was there.
func (r Records[T]) Put(a *Act, key any, value T) {
	text, err := json.Marshal(value)
	must(err, "write as JSON "+r.name())
	var id int64
	err = a.tx.QueryRow(`insert into record (part, kind, key, value) values (?, ?, ?, ?)
		on conflict (part, kind, key) do update set value = excluded.value returning id`,
		r.part, r.kind, fmt.Sprint(key), string(text)).Scan(&id)
	must(err, "write "+r.name())
	for _, l := range a.lists {
		if l.from == r.drawer {
			l.put(id, string(text))
		}
	}
}

// All is every value of the drawer, the oldest first. Changing a value does not
// change its place.
func (r Records[T]) All(a *Act) []T {
	var all []T
	r.each(a, func(_ int64, text string) { all = append(all, r.value(text)) })
	return all
}

// Where is the values of the drawer that fulfil a condition, for a part that wants them
// again and again: only the first question after the start, or after an act that failed,
// goes through the whole drawer. It is called once for each condition. fits looks at
// nothing but the value.
func (r Records[T]) Where(fits func(value T) bool) *Selection[T] { return &Selection[T]{r, fits} }

// All is every value that fulfils the condition now, the oldest first, as in All of
// the drawer.
func (s *Selection[T]) All(a *Act) []T {
	var all []T
	for _, id := range s.list(a).ids {
		var text string
		must(a.tx.QueryRow("select value from record where id = ?", id).Scan(&text), "read "+s.records.name())
		all = append(all, s.records.value(text))
	}
	return all
}

// list is the one that the act has, or a new one.
func (s *Selection[T]) list(a *Act) *list {
	for _, l := range a.lists {
		if l.of == s {
			return l
		}
	}
	l := &list{of: s, from: s.records.drawer, fits: func(text string) bool { return s.fits(s.records.value(text)) }}
	s.records.each(a, l.put)
	a.lists = append(a.lists, l)
	return l
}

// put sets the list right for a record that has this text now. It goes by the text, as
// after a restart: a field that JSON does not keep never counts.
func (l *list) put(id int64, text string) {
	i, in := slices.BinarySearch(l.ids, id)
	switch fits := l.fits(text); {
	case fits && !in:
		l.ids = slices.Insert(l.ids, i, id)
	case in && !fits:
		l.ids = slices.Delete(l.ids, i, i+1)
	}
}

// each goes through the drawer, the oldest record first.
func (r Records[T]) each(a *Act, do func(id int64, text string)) {
	rows, err := a.tx.Query("select id, value from record where part = ? and kind = ? order by id", r.part, r.kind)
	must(err, "read "+r.name())
	defer rows.Close()
	for rows.Next() {
		var id int64
		var text string
		must(rows.Scan(&id, &text), "read "+r.name())
		do(id, text)
	}
	must(rows.Err(), "read "+r.name())
}

// value is what text says, as it was recorded.
func (r Records[T]) value(text string) T {
	var value T
	must(json.Unmarshal([]byte(text), &value), "understand "+r.name())
	return value
}

func (d drawer) name() string { return "the records " + d.part + "/" + d.kind }

// must ends the program if err is one, and says what failed: without its records
// nobody could go on.
func must(err error, what string) {
	if err != nil {
		panic(fmt.Sprintf("storage: cannot %s: %v", what, err))
	}
}
