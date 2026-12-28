package copies

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"core/storage"
)

// fixture is a home whose copies go to the folder to, on this machine.
type fixture struct {
	*testing.T
	home, to string
	now      time.Time
	free     int // KB that have to be free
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
	c.now, c.free = func() time.Time { return f.now }, f.free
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
	f := &fixture{t, filepath.Join(folder, "home"), filepath.Join(folder, "far", "copies"), time.Date(2026, 1, 1, 3, 0, 0, 0, time.Local), 0}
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

// look is what Look says at now, in a program that was started just now.
func (f *fixture) look() (r Report) {
	f.Helper()
	s, err := storage.Open(f.home)
	f.must(err)
	defer s.Close()
	c := New(s)
	c.now = func() time.Time { return f.now }
	s.Act(func(a *storage.Act) error { r = c.Look(a); return nil })
	return r
}

// Protects: copies that are missing for weeks, and nothing says so.
func TestAMissingCopyIsLate(t *testing.T) {
	f := setUp(t)
	is := func(when string, late bool, made time.Time, hour bool, why string) {
		t.Helper()
		r := f.look()
		if !r.Wanted || r.Late != late || !r.Made.Equal(made) || r.Hour != hour || (why == "") != (r.Why == "") ||
			!strings.HasSuffix(strings.TrimSpace(r.Why), why) {
			t.Errorf("%s: %+v", when, r)
		}
	}
	const night = 36 * time.Hour
	if f.step(); f.look() != (Report{}) {
		t.Errorf("nobody has said where copies go: %+v", f.look())
	}

	// The copies go to srv1, whose ssh warns before it does what it is asked.
	programs := t.TempDir()
	f.must(os.WriteFile(filepath.Join(programs, "ssh"), []byte(`#!/bin/sh
while test "$1" != srv1; do shift; done; shift
echo 'Warning: the key is old' >&2; echo 'and so is the program' >&2
exec sh -c "$*"
`), 0700))
	t.Setenv("PATH", programs+string(os.PathListSeparator)+os.Getenv("PATH"))
	copyTo := filepath.Join(f.home, "housekeeping", "copy-to")
	f.must(os.WriteFile(copyTo, []byte("srv1:"+f.to+"\n"), 0600))
	f.must(os.Chtimes(copyTo, f.now, f.now))
	start := f.now
	f.now = start.Add(night)
	is("never, and not late yet", false, time.Time{}, false, "")
	f.now = f.now.Add(time.Minute)
	is("never", true, time.Time{}, false, "")

	f.now = start
	f.step()
	is("good", false, start, true, "")
	f.now = start.Add(time.Hour)
	f.step()
	is("still good", false, start, true, "")

	setLastCopy := func(last record) {
		t.Helper()
		s, err := storage.Open(f.home)
		f.must(err)
		defer s.Close()
		f.must(s.Act(func(a *storage.Act) error { done.Put(a, only, last); return nil }))
	}
	// The night arrived, but the reply was lost before the day was recorded here.
	setLastCopy(record{Why: "lost reply"})
	f.must(os.WriteFile(filepath.Join(f.home, "part/file"), []byte("new work"), 0600))
	f.now = start.Add(23 * time.Hour)
	f.step()
	f.nights("2026-01-01")
	text, err := os.ReadFile(filepath.Join(f.to, "2026-01-01/part/file"))
	f.must(err)
	if string(text) != "work" {
		t.Errorf("the same night was copied again: %q", text)
	}
	is("found again", false, start, false, "")

	checkAge := func(made time.Time, hour bool) {
		t.Helper()
		f.now = made.Add(night)
		is("exactly 36 hours", false, made, hour, "")
		f.now = made.Add(37 * time.Hour)
		is("late without a failed try", true, made, hour, "")
		f.free = 1 << 40
		f.step()
		is("late and refused", true, made, hour, " GB are free on srv1, and 1048576 are needed.")
		f.free = 0
	}
	checkAge(start, false)
	f.step()
	made := f.now
	is("good again", false, made, true, "")
	checkAge(made, true)

	// The version before writes only the day.
	f.now = made
	setLastCopy(record{Day: "2026-01-02"})
	is("without an hour", false, time.Date(2026, 1, 2, 3, 0, 0, 0, time.Local), false, "")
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

// Protects: a night that cannot be put back, or has a pack of the night before. Nobody would notice for months.
func TestPackedNightsComeBack(t *testing.T) {
	f := setUp(t)
	f.copyTo()
	write := func(name, text string) {
		f.Helper()
		path := filepath.Join(f.home, name)
		f.must(os.MkdirAll(filepath.Dir(path), 0700))
		f.must(os.WriteFile(path, []byte(text), 0600))
		old := time.Date(2025, 12, 1, 0, 0, 0, 5000, time.Local)
		f.must(os.Chtimes(path, old, old))
	}
	keep, err := os.ReadFile("../../keep.sh")
	f.must(err)
	write("housekeeping/keep.sh", string(keep))
	for _, name := range []string{"idle", "busy", "stuck", "torn"} {
		write("agents/sessions/"+name+"/said \n\"1\"", name)
		write("agents/trace/"+name+"/deep/log", name)
	}
	write("agents/sessions/busy/gone", "gone")
	write("agents/single", "single")
	write("agents/sessions/wrong/work", "work")
	write(`agents/trace/idle/z\n`, "literal")
	write("agents/trace/idle/z\n", "line end")
	write("agents/trace/idle/zz \t\"[?]*\\  ", "spaces")
	for _, name := range []string{"one", "two"} {
		write("machines/folders/project/"+name+"/file", name)
		write("machines/folders/project/"+name+"/.git", "gitdir: nowhere")
	}
	const note = "machines/folders/project/two/note"
	write(note, "work A")
	write("machines/folders/project/one/sample.packed.txz", "fixture data")
	f.must(os.Mkdir(filepath.Join(f.home, "agents/sessions/omitted"), 0700))
	f.must(os.Mkdir(filepath.Join(f.home, "agents/sessions/idle/empty"), 0700))
	// A link is data: even a .git at its destination must not split idle and leave the pipe loose.
	outside := t.TempDir()
	f.must(os.Mkdir(filepath.Join(outside, ".git"), 0700))
	f.must(os.Symlink(outside, filepath.Join(f.home, "agents/sessions/idle/link")))
	pipe := filepath.Join(f.home, "agents/sessions/idle/pipe")
	f.must(syscall.Mkfifo(pipe, 0600))
	f.must(exec.Command("git", "init", "-q", "--bare", filepath.Join(f.home, "projects/p.git")).Run())

	f.must(errors.Join(os.Chmod(filepath.Join(f.home, "projects"), 0700), os.Chmod(filepath.Join(f.home, "projects/p.git"), 0700)))

	// This tar fails for stuck, breaks off torn, silently skips omitted, and substitutes a name for wrong.
	// This rsync fails while there is a file refuse.
	programs := t.TempDir()
	for name, script := range map[string]string{"tar": `test "$4" = -cJf || exec "$REAL" "$@"
cat > "$0.names"
if grep -q /omitted "$0.names"; then exec "$REAL" -cJf "$5" -T /dev/null; fi
if grep -q /wrong "$0.names"; then exec "$REAL" --no-recursion -cJf "$5" ./sessions/wrong ./single; fi
"$REAL" "$@" < "$0.names" || exit
if grep -q /stuck "$0.names"; then echo stuck >&2; exit 1; fi
if grep -q /torn "$0.names"; then head -c 100 "$5" > "$0.half"; cp "$0.half" "$5"; fi
`, "rsync": `test ! -e "$0.refuse" || exit 1
exec "$REAL" "$@"
`} {
		real, err := exec.LookPath(name)
		f.must(err)
		f.must(os.WriteFile(filepath.Join(programs, name), []byte("#!/bin/sh\nREAL='"+real+"'\n"+script), 0700))
	}
	t.Setenv("PATH", programs+string(os.PathListSeparator)+os.Getenv("PATH"))
	made := func() map[string]fs.FileInfo {
		all := map[string]fs.FileInfo{}
		entries, err := os.ReadDir(filepath.Join(f.home, "housekeeping/cache/packs"))
		f.must(err)
		for _, e := range entries {
			info, err := e.Info()
			f.must(err)
			all[e.Name()] = info
		}
		return all
	}

	first := f.listing(f.home)
	f.must(os.WriteFile(filepath.Join(programs, "rsync.refuse"), nil, 0600))
	f.step()
	f.nights()
	before := made()
	f.must(os.Remove(filepath.Join(programs, "rsync.refuse")))
	f.step()
	kept := 0
	for name, info := range made() {
		if old := before[name]; old != nil && os.SameFile(old, info) {
			kept++
		}
	}
	if len(before) != 6 || len(made()) != 6 || kept != 5 { // the records are new each time
		t.Errorf("after a try that failed there were %d packs, then %d, and %d of them were not made again", len(before), len(made()), kept)
	}
	f.must(os.Rename(filepath.Join(f.home, "agents/sessions/busy/said \n\"1\""), filepath.Join(f.home, "agents/sessions/busy/longer")))
	f.must(os.Remove(filepath.Join(f.home, "agents/sessions/busy/gone")))
	f.must(os.Remove(filepath.Join(outside, ".git")))
	write(note, "work B") // Only the bytes change: write sets the same time, down to the nanosecond.
	second := f.listing(f.home)
	sent := func(pack string) []byte {
		text, err := os.ReadFile(filepath.Join(f.to, "2026-01-01", pack+".packed.txz"))
		f.must(err)
		return text
	}
	damage := func(pack string, change func([]byte) []byte) {
		f.Helper()
		want := sent(pack)
		for name, info := range made() {
			path := filepath.Join(f.home, "housekeeping/cache/packs", name)
			text, err := os.ReadFile(path)
			f.must(err)
			if slices.Equal(text, want) {
				f.must(os.WriteFile(path, change(text), 0600))
				f.must(os.Chtimes(path, info.ModTime(), info.ModTime()))
				return
			}
		}
		t.Fatalf("%s is not in the cache", pack)
	}
	damage("housekeeping/used", func(text []byte) []byte {
		text[len(text)/2] ^= 1
		return text
	})
	damage("machines/one", func([]byte) []byte { return sent("machines/two") }) // valid, same count, wrong names
	f.now = f.now.AddDate(0, 0, 1)
	f.step()
	f.must(os.Remove(pipe)) // rsync does not send loose pipes when nothing can be packed.
	write("housekeeping/keep.sh", "of a version before there were packs")
	third := f.listing(f.home)
	f.now = f.now.AddDate(0, 0, 1)
	f.step()
	nights := []string{"2026-01-01", "2026-01-02", "2026-01-03"}
	f.nights(nights...)

	packs := func(night string) (all []string) {
		for _, pattern := range []string{"*.packed.txz", "*/*.packed.txz"} {
			some, _ := filepath.Glob(filepath.Join(f.to, night, pattern))
			for _, path := range some {
				all = append(all, strings.TrimPrefix(path, filepath.Join(f.to, night)+"/"))
			}
		}
		return all
	}
	want := []string{"records.db.packed.txz", "agents/busy.packed.txz", "agents/idle.packed.txz", "housekeeping/used.packed.txz", "machines/one.packed.txz", "machines/two.packed.txz"}
	for i, want := range [][]string{want, want, nil} {
		if got := packs(nights[i]); !slices.Equal(got, want) {
			t.Errorf("the packs of %s: %q, not %q", nights[i], got, want)
		}
	}
	same := func(name string) bool {
		a, err := os.Stat(filepath.Join(f.to, nights[0], name))
		b, err2 := os.Stat(filepath.Join(f.to, nights[1], name))
		f.must(errors.Join(err, err2))
		return os.SameFile(a, b)
	}
	if !same("agents/idle.packed.txz") || same("agents/busy.packed.txz") {
		t.Error("the pack of an agent that did nothing was sent again, or that of one at work was not")
	}

	var steps []string
	for _, line := range strings.Split(string(keep), "\n") {
		if line, is := strings.CutPrefix(line, "#     find "); is {
			steps = append(steps, "find "+line)
		}
	}
	if len(steps) != 3 {
		t.Fatalf("the steps in keep.sh: %q", steps)
	}
	for i, want := range []map[string]string{first, second, third} {
		put := filepath.Join(t.TempDir(), "home")
		f.must(exec.Command("rsync", "-rlpt", filepath.Join(f.to, nights[i])+"/", put+"/").Run())
		back := func(want ...string) {
			t.Helper()
			cmd := exec.Command("sh", "-c", strings.Join(steps, "\n"))
			cmd.Dir = put
			said, err := cmd.Output()
			f.must(err)
			got := strings.Split(string(said), "\n")
			want = append(want, "") // Each name ends in a newline.
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("put back, %s says did not come back: %q, not %q", nights[i], said, want[1:])
			}
		}
		back()
		got := f.listing(put)
		for name := range want {
			if got[name] != want[name] {
				t.Errorf("put back, %s has %q as %q, and the home had %q", nights[i], name, got[name], want[name])
			}
		}
		if len(got) != len(want) {
			t.Errorf("put back, %s has %d files and folders, and the home had %d", nights[i], len(got), len(want))
		}
		if s, err := os.ReadFile(filepath.Join(put, "records.db")); err != nil || !strings.HasPrefix(string(s), "SQLite") {
			t.Errorf("the records of %s: %v", nights[i], err)
		}
		const marker = "./machines/folders/project/worker/.git/left-out"
		f.must(os.MkdirAll(filepath.Dir(filepath.Join(put, marker)), 0700))
		const root, inside = "./bad.packed.txz", "./agents/bad.packed.txz"
		for _, missing := range [][]string{{root}, {inside}, {marker}, {root, inside, marker}} {
			for _, name := range missing {
				f.must(os.WriteFile(filepath.Join(put, name), []byte("unreadable"), 0600))
			}
			back(missing...)
			for _, name := range missing {
				f.must(os.Remove(filepath.Join(put, name)))
			}
		}
	}
}

// listing is what the files and folders of a home are, but for the records and what the copy leaves out.
func (f *fixture) listing(home string) map[string]string {
	f.Helper()
	all := map[string]string{}
	f.must(filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(home, path)
		switch name {
		case ".", "lock", "records.db", "records.db-wal", "records.db-shm", "housekeeping/versions/old":
			return nil
		case "housekeeping/cache":
			return fs.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		all[name] = info.Mode().String()
		if d.Type() == fs.ModeSymlink {
			to, err := os.Readlink(path)
			all[name] += to
			return err
		}
		if d.Type().IsRegular() {
			text, err := os.ReadFile(path)
			all[name] += info.ModTime().Format(time.DateTime) + string(text) // the rsync of macOS sends whole seconds
			return err
		}
		return nil
	}))
	return all
}

func (f *fixture) until(what string, is func() bool) {
	f.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.Fatalf("not in 20 seconds: %s", what)
		}
	}
}
