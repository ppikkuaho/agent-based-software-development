package copies

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"core/storage"
)

// fixture is a home whose copies go to the folder to, on this machine.
type fixture struct {
	*testing.T
	home, to string
	now      time.Time
}

func (f *fixture) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

// step is one Step of a program that was started just now.
func (f *fixture) step() {
	f.Helper()
	s, err := storage.Open(f.home)
	f.must(err)
	defer s.Close()
	c := New(s)
	c.now, c.free = func() time.Time { return f.now }, 0
	if again := c.Step(); !again.Equal(f.now.Add(10 * time.Minute)) {
		f.Errorf("at %v it asks for %v", f.now, again)
	}
}

// nights is all that is in the folder of the copies.
func (f *fixture) nights(want ...string) {
	f.Helper()
	entries, _ := os.ReadDir(f.to)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		f.Errorf("at %v there is %q, not %q", f.now, got, want)
	}
}

func setUp(t *testing.T) *fixture {
	folder := t.TempDir()
	f := &fixture{t, filepath.Join(folder, "home"), filepath.Join(folder, "far", "copies"), time.Date(2026, 1, 1, 3, 0, 0, 0, time.Local)}
	f.must(os.MkdirAll(filepath.Join(f.home, "housekeeping"), 0700))
	f.must(os.MkdirAll(filepath.Join(f.home, "part"), 0700))
	f.must(os.WriteFile(filepath.Join(f.home, "part", "file"), []byte("work"), 0600))
	for _, version := range []string{"old", "used"} {
		f.must(os.MkdirAll(filepath.Join(f.home, "housekeeping", "versions", version), 0700))
	}
	f.must(os.WriteFile(filepath.Join(f.home, "housekeeping", "current"), []byte(filepath.Join(f.home, "housekeeping", "versions", "used")+"\n"), 0600))
	return f
}

func (f *fixture) copyTo() {
	f.must(os.WriteFile(filepath.Join(f.home, "housekeeping", "copy-to"), []byte(f.to+"\n"), 0600))
}

// Protects: a missing copy that nobody notices.
func TestOneCopyEachNightAndSevenStay(t *testing.T) {
	f := setUp(t)
	f.step()
	f.nights() // nobody has said where to

	f.copyTo()
	far := filepath.Dir(f.to)
	f.must(os.WriteFile(far, nil, 0600)) // in the way
	f.step()
	f.must(os.Remove(far))
	torn := filepath.Join(f.home, "projects", "torn.git") // its main is a commit that is not there
	f.must(exec.Command("git", "init", "-q", "--bare", "-b", "main", torn).Run())
	f.must(os.WriteFile(filepath.Join(torn, "refs/heads/main"), []byte(strings.Repeat("1", 40)+"\n"), 0600))
	f.now = f.now.Add(10 * time.Minute)
	f.step()
	f.nights()
	f.must(os.RemoveAll(torn))
	f.now = f.now.Add(10 * time.Minute)
	f.step()
	f.nights("2026-01-01")
	if folder, err := os.Stat(f.to); err != nil || folder.Mode().Perm() != 0700 {
		t.Errorf("the folder of the copies: %v, %v", folder, err)
	}

	for folder, want := range map[string]int{filepath.Join(f.to, "2026-01-01"): 1, f.home: 2} { // the copy has only the one in use
		if all, _ := filepath.Glob(filepath.Join(folder, "housekeeping/versions/*")); len(all) != want || filepath.Base(all[want-1]) != "used" {
			t.Errorf("the versions in %s: %q", folder, all)
		}
	}

	f.must(os.RemoveAll(f.to))
	f.now = time.Date(2026, 1, 2, 2, 59, 0, 0, time.Local)
	f.step()
	f.nights() // the night has its copy, so none was made again

	for day := 2; day <= 8; day++ {
		f.now = time.Date(2026, 1, day, 3, 0, 0, 0, time.Local)
		f.step()
	}
	f.nights("2026-01-02", "2026-01-03", "2026-01-04", "2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08")
	f.now = time.Date(2026, 1, 10, 1, 0, 0, 0, time.Local) // the Mac was off at 03:00 on the 9th
	f.step()
	f.nights("2026-01-03", "2026-01-04", "2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09")
}

// Protects: a copy that was broken off, or put together from two, and looks good.
func TestProgramEndsDuringACopy(t *testing.T) {
	if home := os.Getenv("COPIES_TEST_HOME"); home != "" { // the program that ends
		(&fixture{T: t, home: home, now: time.Date(2026, 1, 1, 3, 0, 0, 0, time.Local)}).step()
		return
	}
	f := setUp(t)
	f.copyTo()
	// An rsync that goes on without its program, until the file stop is there.
	programs := t.TempDir()
	stop := filepath.Join(programs, "stop")
	f.must(os.WriteFile(filepath.Join(programs, "rsync"), []byte(`#!/bin/sh
for to; do :; done
while test ! -e "$COPIES_TEST_STOP"; do mkdir -p "$to"; echo half > "$to/half"; done 2> /dev/null
rm "$COPIES_TEST_STOP"
`), 0700))
	program := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	program.Env = append(os.Environ(), "COPIES_TEST_HOME="+f.home, "COPIES_TEST_STOP="+stop,
		"PATH="+programs+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.must(program.Start())
	f.until("the copy has begun", func() bool {
		half, _ := filepath.Glob(filepath.Join(f.to, "*", "half"))
		return len(half) > 0
	})
	program.Process.Kill()
	program.Wait()

	f.step()
	f.must(os.WriteFile(stop, nil, 0600))
	f.until("the first rsync has ended", func() bool { _, err := os.Stat(stop); return err != nil })
	night := filepath.Join(f.to, "2026-01-01")
	if text, err := os.ReadFile(filepath.Join(night, "part", "file")); string(text) != "work" {
		t.Errorf("the copy has %q: %v", text, err)
	}
	if _, err := os.Stat(filepath.Join(night, "half")); err == nil {
		t.Error("the copy has something of the one that was broken off")
	}

	f.now = f.now.AddDate(0, 0, 1)
	f.step()
	f.nights("2026-01-01", "2026-01-02") // and nothing unfinished
}

func (f *fixture) until(what string, is func() bool) {
	f.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.Fatalf("not in 20 seconds: %s", what)
		}
	}
}
