// Package copies knows when a copy is due, the way to the other machine and how
// many copies stay.
package copies

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"core/storage"
)

type Copies struct {
	store  *storage.Store
	folder string
	now    func() time.Time
	free   int // KB that have to be free where the copy goes
}

type record struct {
	Day  string    // the night of the last good copy
	Made time.Time // when that was begun; zero if only the night is known
	Why  string    // what the last try said, if it failed
}

const only = "only" // the key of the record

var done = storage.Of[record]("housekeeping", "copy")

func New(s *storage.Store) *Copies {
	return &Copies{s, s.Folder("housekeeping"), time.Now, 11 << 20}
}

// Report is how the nightly copy stands. All is empty if nobody has said where copies go.
type Report struct {
	Wanted bool      // somebody has said where copies go
	Late   bool      // for more than a day and a half there was no good copy
	Made   time.Time // the last good copy; zero: there is none
	Hour   bool      // whether the hour of Made is known, and not only the day
	Why    string    // what the last try said, if it failed; its last line says what was wrong
}

// Look goes by the age alone: a try that hangs or never began leaves no error.
func (c *Copies) Look(a *storage.Act) Report {
	place, err := os.Stat(filepath.Join(c.folder, "copy-to"))
	if err != nil {
		return Report{}
	}
	last, _ := done.Get(a, only)
	made, since := last.Made, last.Made
	if last.Day == "" {
		since = place.ModTime()
	} else if made.IsZero() {
		day, _ := time.ParseInLocation(time.DateOnly, last.Day, time.Local)
		made = day.Add(3 * time.Hour) // no copy of that night is older
		since = made
	}
	return Report{Wanted: true, Late: c.now().Sub(since) > 36*time.Hour, Made: made, Hour: !last.Made.IsZero(), Why: last.Why}
}

// Step makes the copy if one is due. When it is called, and what it returns, is
// said at the loop of Housekeeping. It always asks for ten minutes later, not for
// the next night: a timer stands still while the Mac sleeps.
func (c *Copies) Step() (again time.Time) {
	if err := c.night(); err != nil {
		log.Printf("no copy was made tonight, the next try is in ten minutes: %v", err)
		c.store.Act(func(a *storage.Act) error {
			r, _ := done.Get(a, only)
			r.Why = err.Error()
			done.Put(a, only, r)
			return nil
		})
	}
	return c.now().Add(10 * time.Minute)
}

// night makes the copy of the last night that began at 03:00, unless there is one.
// The file copy-to says where: MACHINE:FOLDER, or a folder here. Without it there
// is no copy.
func (c *Copies) night() error {
	text, err := os.ReadFile(filepath.Join(c.folder, "copy-to"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	began := c.now()
	day := began.Add(-3 * time.Hour).Format(time.DateOnly)
	var last record
	c.store.Act(func(a *storage.Act) error { last, _ = done.Get(a, only); return nil })
	if last.Day == day {
		return nil
	}
	if err := c.send(strings.TrimSpace(string(text)), day); err != nil {
		return err
	}
	return c.store.Act(func(a *storage.Act) error { done.Put(a, only, record{Day: day, Made: began}); return nil })
}

// send makes the copy and brings it to the folder to. If the program ends, its cp
// and rsync can go on and still write. So each try has names of its own, here and
// there, and what cannot be removed yet is left to the next one.
func (c *Copies) send(to, day string) error {
	try := strconv.FormatInt(time.Now().UnixNano(), 10)
	machine, folder, far := strings.Cut(to, ":")
	if !far {
		machine, folder = "this machine", to
	}
	shell := []string{"sh", "-s"}
	// ssh ends by itself a minute after the connection has died.
	ssh := []string{"ssh", "-o", "ControlPath=none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=20", "-o", "ServerAliveCountMax=3"}
	if far {
		shell = append(append(ssh, machine), shell...)
	}

	before, err := run(ready, append(shell, folder, day, strconv.Itoa(c.free), machine)...)
	if err != nil || before == day {
		return err
	}
	copies := filepath.Join(c.folder, "cache", "copy")
	clear := func() {
		if err := os.RemoveAll(copies); err != nil {
			log.Printf("an old copy here stays until the next one is made: %v", err)
		}
	}
	clear()
	defer clear()
	if err := os.MkdirAll(copies, 0700); err != nil {
		return err
	}
	home := filepath.Join(copies, try)
	if err := c.store.Copy(home); err != nil {
		return err
	}
	if err := onlyInUse(home); err != nil { // A copy that is too large is better than none.
		log.Printf("the copy takes old versions along: %v", err)
	}
	// Git may tidy up while it is copied, and then something can be missing.
	repositories, err := filepath.Glob(filepath.Join(home, "projects", "*.git"))
	if err != nil {
		return err
	}
	for _, r := range repositories {
		if _, err := run("", "git", "--git-dir="+r, "fsck", "--connectivity-only", "--no-dangling", "--no-progress"); err != nil {
			return err
		}
	}
	part := day + "." + try + ".part"
	rsync := []string{"rsync", "-rlpt", "-e", strings.Join(ssh, " ")}
	if before != "" {
		rsync = append(rsync, "--link-dest=../"+before)
	}
	if _, err := run("", append(rsync, home+"/", to+"/"+part+"/")...); err != nil {
		return err
	}
	_, err = run(whole, append(shell, folder, day, part)...)
	return err
}

// onlyInUse removes from the copy in home all versions but the one that current
// names. The others can be built again.
func onlyInUse(home string) error {
	root, err := os.OpenRoot(filepath.Join(home, "housekeeping")) // and nothing outside it is removed
	if err != nil {
		return err
	}
	defer root.Close()
	current, err := root.ReadFile("current")
	if err != nil {
		return err
	}
	used := filepath.Base(strings.TrimSpace(string(current)))
	if _, err := root.Stat("versions/" + used); err != nil {
		return err
	}
	versions, err := fs.ReadDir(root.FS(), "versions")
	for _, v := range versions {
		if v.Name() != used {
			err = errors.Join(err, root.RemoveAll("versions/"+v.Name()))
		}
	}
	return err
}

// The two scripts run where the copy goes. A folder gets another name before it is
// removed: a removal that is broken off leaves nothing that looks like a night, and
// a try whose connection died cannot make its half removed copy a good one. The
// braces see to it that a script that arrives in part does nothing.

// ready is given FOLDER DAY KB MACHINE. It says which night is the last; if that is DAY,
// the copy is there already, and only the program had not heard of it.
const ready = `{
set -eu
umask 077
mkdir -p "$1"; chmod 700 "$1"; cd "$1"
for old in *.part; do test ! -e "$old" || mv "$old" "$old.gone"; done
rm -rf ./*.gone || :
if test -e "$2"; then echo "$2"; exit; fi
free=$(df -Pk . | awk 'END { print $4 }')
gb=1048576 # rounded down, or 10.99 would look like enough
test "$free" -ge "$3" || { echo "only $((free / gb)).$((free % gb * 10 / gb)) GB are free on $4, and $(($3 / gb)) are needed." >&2; exit 1; }
ls -d ????-??-?? 2> /dev/null | tail -n 1
}`

// whole is given FOLDER DAY PART. PART has arrived whole and becomes the copy of
// DAY; then seven nights stay.
const whole = `{
set -eu
cd "$1"
sync
mv "$3" "$2"
ls -d ????-??-?? | sort -r | tail -n +8 | while read -r old; do mv "$old" "$old.gone"; done
rm -rf ./*.gone || :
}`

// run gives what the command writes. The error has all its words, on lines of their own.
func run(input string, command ...string) (string, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin = strings.NewReader(input)
	var words bytes.Buffer
	cmd.Stderr = &words
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w\n%s%s", strings.Join(command, " "), err, words.Bytes(), out)
	}
	return strings.TrimSpace(string(out)), nil
}
