// Package versions knows the folders of the versions, and how one is tried and
// turned back.
//
// It shares four files with keep.sh, which starts the program: `next` has the path
// on trial and `current` the path in use. Writing `failed` turns back that exact
// exchange folder (first line), keeping what it said (the rest). Only then is
// `next` removed, before starting `current`. `ended` is only for people.
package versions

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"core/storage"
)

// Trial is how long a new version has to run before it stays in use. Only tests
// change it.
var Trial = 10 * time.Second

const (
	second = "20060102-150405" // names a version at keep.sh install
	moment = second + ".000"   // names a version here, and its copy; the order of names is that of age
)

// record is the latest exchange. The version before has to understand it too.
type record struct {
	Coming         string // the build that Use was given, until the exchange is over
	Folder         string // its place among the versions
	Failed, Reason string // the build, if it did not come into use
}

const only = "only" // the key of the record

var exchanges = storage.Of[record]("housekeeping", "version")

type Versions struct {
	store   *storage.Store
	end     func()
	folder  string    // of Housekeeping
	began   time.Time // the first Step; zero before it
	onTrial string    // this program's own version, if it has yet to show that it stays up
}

// TurnBack finishes a rollback interrupted under an older keep.sh. The returning
// version settles the exchange, not the failed trial.
func TurnBack(home string) bool {
	folder := filepath.Join(home, "housekeeping")
	next := read(folder, "next")
	if next == "" {
		return false
	}
	if failed, _ := failure(folder); next != failed {
		return false
	}
	removeNext(folder)
	return true
}

func New(s *storage.Store, end func()) *Versions {
	return &Versions{store: s, end: end, folder: s.Folder("housekeeping")}
}

// Own is the folder of the program that runs, and the commit it was built from, as
// go build has put it in.
func Own() (folder, commit string) {
	program, err := os.Executable()
	if err != nil {
		panic(err)
	}
	about, _ := debug.ReadBuildInfo()
	for _, s := range about.Settings { // the revision comes first
		if s.Key == "vcs.revision" {
			commit = s.Value
		} else if s.Key == "vcs.modified" && s.Value == "true" {
			commit += ", files were changed when it was built"
		}
	}
	return filepath.Dir(program), commit
}

// Look says what the latest exchange has come to. All is empty once its version is up.
func Look(a *storage.Act) (coming, failed, reason string) {
	r, _ := exchanges.Get(a, only)
	return r.Coming, r.Failed, r.Reason
}

// Use records that the version in folder is to come into use. A Step follows once
// the act is recorded.
func (v *Versions) Use(a *storage.Act, folder string) error {
	if r, _ := exchanges.Get(a, only); r.Coming != "" {
		return fmt.Errorf("%s is still coming into use", r.Coming)
	}
	if _, err := exec.LookPath(folder + "/core"); err != nil { // build.sh puts it there last
		return fmt.Errorf("%s is no version that core/build.sh has made: %w", folder, err)
	}
	exchanges.Put(a, only, record{Coming: folder, Folder: filepath.Join(v.folder, "versions", time.Now().Format(moment))})
	return nil
}

// Step goes on with the version that is coming into use. When it is called, and
// what it returns, is said at the loop of Housekeeping. A file that cannot be read
// or written ends the program: keep.sh then goes on with what the files say.
func (v *Versions) Step() (again time.Time) {
	next := read(v.folder, "next")
	if v.began.IsZero() {
		// TurnBack ruled out a failed trial before startup. The keeper cannot
		// record another failure until this program ends.
		v.began, v.onTrial = time.Now(), next
	}
	if v.onTrial != "" {
		if up := v.began.Add(Trial); time.Now().Before(up) {
			return up
		}
		// In this order: a version that is in both files counts as up at keep.sh.
		v.write("current", v.onTrial)
		removeNext(v.folder)
		v.onTrial = ""
	} else if next != "" {
		return time.Time{} // This program is ending for it.
	}

	var r record
	v.store.Act(func(a *storage.Act) error { r, _ = exchanges.Get(a, only); return nil })
	failed, said := failure(v.folder)
	switch {
	case r.Coming == "":
	case r.Folder == failed:
		v.over(record{Failed: r.Coming, Reason: said})
	case r.Folder == read(v.folder, "current"):
		v.over(record{})
	default:
		if err := v.prepare(r); err != nil {
			v.over(record{Failed: r.Coming, Reason: err.Error()})
			break
		}
		v.write("next", r.Folder)
		v.end()
	}
	return time.Time{}
}

// over ends the exchange, and result is what stays of it.
func (v *Versions) over(result record) {
	if result.Failed != "" {
		log.Printf("housekeeping: %s did not come into use: %s", result.Failed, result.Reason)
	}
	v.store.Act(func(a *storage.Act) error { exchanges.Put(a, only, result); return nil })
}

// prepare makes the version's folder and the copy of the records, also where an
// earlier try was broken off.
func (v *Versions) prepare(r record) error {
	// A clone, so that what is in use can neither change nor vanish with the build.
	how := "-Rp"
	if runtime.GOOS == "darwin" {
		how = "-cRp"
	}
	err := errors.Join(os.RemoveAll(r.Folder), os.MkdirAll(filepath.Dir(r.Folder), 0700))
	if err != nil {
		return err
	}
	if said, err := exec.Command("cp", how, r.Coming+"/.", r.Folder).CombinedOutput(); err != nil {
		return fmt.Errorf("copy the version: %w: %s", err, said)
	}
	return v.copyRecords(filepath.Base(r.Folder))
}

// copyRecords makes cache/before/NAME.db. It says that no version is coming, or
// the same one would come again once somebody has put the copy back. Only a whole
// copy gets that name.
func (v *Versions) copyRecords(name string) error {
	before := filepath.Join(v.folder, "cache", "before")
	work := filepath.Join(before, "new")
	if err := errors.Join(os.RemoveAll(work), os.MkdirAll(work, 0700)); err != nil {
		return err
	}
	if err := v.store.CopyRecords(filepath.Join(work, "records.db")); err != nil {
		return err
	}
	s, err := storage.Open(work)
	if err != nil {
		return err
	}
	s.Act(func(a *storage.Act) error { exchanges.Put(a, only, record{}); return nil })
	s.Close()
	return errors.Join(os.Rename(filepath.Join(work, "records.db"), filepath.Join(before, name+".db")), os.RemoveAll(work))
}

func failure(folder string) (path, reason string) {
	path, reason, _ = strings.Cut(read(folder, "failed"), "\n")
	return path, reason
}

func removeNext(folder string) { must(os.Remove(filepath.Join(folder, "next"))) }

// read is what the file name has, without the last end of line; "" if there is none.
func read(folder, name string) string {
	text, err := os.ReadFile(filepath.Join(folder, name))
	if !errors.Is(err, fs.ErrNotExist) {
		must(err)
	}
	return strings.TrimSuffix(string(text), "\n")
}

func (v *Versions) write(name, text string) {
	must(storage.Replace(filepath.Join(v.folder, name), text+"\n", 0600))
}

func must(err error) {
	if err != nil {
		panic(fmt.Sprintf("housekeeping: the files shared with keep.sh: %v", err))
	}
}
