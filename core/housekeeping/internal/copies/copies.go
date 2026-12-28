// Package copies knows when a copy is due, the way to the other machine and how
// many copies stay.
package copies

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	fresh, err := c.send(strings.TrimSpace(string(text)), day)
	if err != nil {
		return err
	}
	if !fresh {
		began = time.Time{} // We know the night, not when the earlier try began.
	}
	return c.store.Act(func(a *storage.Act) error { done.Put(a, only, record{Day: day, Made: began}); return nil })
}

// send reports whether it made the copy in to rather than found it there.
// If the program ends, its cp and rsync can go on and still write. So each try
// has names of its own, here and there, and what cannot be removed yet is left
// to the next one.
func (c *Copies) send(to, day string) (bool, error) {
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
		return false, err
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
		return false, err
	}
	home := filepath.Join(copies, try)
	if err := c.store.Copy(home); err != nil {
		return false, err
	}
	if err := onlyInUse(home); err != nil { // A copy that is too large is better than none.
		log.Printf("the copy takes old versions along: %v", err)
	}
	// Git may tidy up while it is copied, and then something can be missing.
	repositories, err := filepath.Glob(filepath.Join(home, "projects", "*.git"))
	if err != nil {
		return false, err
	}
	for _, r := range repositories {
		if _, err := run("", "git", "--git-dir="+r, "fsck", "--connectivity-only", "--no-dangling", "--no-progress"); err != nil {
			return false, err
		}
	}
	if err := pack(home, filepath.Join(c.folder, "cache", "packs"), repositories); err != nil {
		log.Printf("packing the copy: %v", err)
	}
	part := day + "." + try + ".part"
	// c, or a pack that was damaged there would be linked, damaged, into every night.
	rsync := []string{"rsync", "-rlptc", "-e", strings.Join(ssh, " ")}
	if before != "" {
		rsync = append(rsync, "--link-dest=../"+before)
	}
	if _, err := run("", append(rsync, home+"/", to+"/"+part+"/")...); err != nil {
		return false, err
	}
	_, err = run(arrived, append(shell, folder, day, part)...)
	return err == nil, err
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

// pack puts packs in place of what lies in the copy in home: of the folders
// PART/KIND/NAME one for each NAME in a part, PART/NAME.packed.txz, and one of the
// records. If repositories lie one deeper, as PART/KIND/X/NAME, NAME is theirs. The
// repositories of projects stay: Git has packed them, and only what is new in them
// has to be sent. The head of keep.sh says how packs are unpacked; with one that
// does not, nothing is packed.
//
// The packs stay in the folder cache until what they hold has changed. So the same
// file goes along the next night, and is not sent again.
func pack(home, cache string, repositories []string) error {
	steps, err := os.ReadFile(filepath.Join(home, "housekeeping", "keep.sh"))
	if !bytes.Contains(steps, []byte("packed.txz")) {
		return fmt.Errorf("its keep.sh does not say how to unpack it: %v", err)
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	type content struct {
		tops, names []string // from home, and from the folder of the pack
		sum         hash.Hash
	}
	packs := map[string]*content{}
	var top string // the folder that the walk is in, one of p.tops
	var p *content
	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(home, path)
		parts := strings.Split(name, "/")
		if !strings.HasPrefix(name, top+"/") {
			of := filepath.Join(parts[0], filepath.Base(name))
			switch {
			case slices.Contains(repositories, path):
				return fs.SkipDir
			case name == "records.db":
				of = name
			case len(parts) < 3 || !d.IsDir():
				return nil
			case len(parts) == 3: // A folder of repositories is not one pack: each has its own.
				inner, err := hasRepositories(path)
				if err != nil {
					return err
				}
				if inner {
					return nil
				}
			}
			if packs[of] == nil {
				packs[of] = &content{sum: sha256.New()}
				fmt.Fprintln(packs[of].sum, packed, "with contents") // Never reuse a metadata-only key.
			}
			top, p = name, packs[of]
			p.tops = append(p.tops, name)
		}
		member := "./" + strings.TrimPrefix(name, parts[0]+"/")
		if d.IsDir() {
			member += "/" // tar lists directories with their final slash.
		}
		p.names = append(p.names, member)
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(p.sum, "%q %v\n", name, info.Mode())
		if !d.IsDir() { // The time of a folder can be new in each copy.
			fmt.Fprintln(p.sum, info.Size(), info.ModTime().UnixNano())
		}
		if info.Mode().IsRegular() {
			return hashContents(p.sum, path, info.Size())
		}
		if d.Type() == fs.ModeSymlink {
			to, err := os.Readlink(path)
			fmt.Fprintf(p.sum, "%q\n", to)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home) // and nothing outside it is removed
	if err != nil {
		return err
	}
	defer root.Close()
	used := map[string]bool{}
	for of, p := range packs {
		name := fmt.Sprintf("%x", p.sum.Sum(nil))
		used[name] = true
		err := keep(filepath.Join(cache, name), filepath.Join(home, filepath.Dir(of)), p.names)
		if err == nil {
			err = os.Link(filepath.Join(cache, name), filepath.Join(home, of+".packed.txz"))
		}
		if err != nil { // A copy that is too large is better than none.
			log.Printf("%q goes unpacked: %v", p.tops, err)
			continue
		}
		for _, top := range p.tops {
			if err := root.RemoveAll(top); err != nil {
				log.Printf("%s goes packed and unpacked: %v", top, err)
			}
		}
	}
	old, err := os.ReadDir(cache)
	for _, o := range old {
		if !used[o.Name()] {
			err = errors.Join(err, os.Remove(filepath.Join(cache, o.Name())))
		}
	}
	return err
}

// hashContents adds exactly the number of bytes announced by the metadata:
// the next member begins there, whatever the file contains.
func hashContents(sum hash.Hash, path string, size int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	n, err := io.Copy(sum, file)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: read %d bytes, expected %d", path, n, size)
	}
	return nil
}

// hasRepositories looks for NAME/.git. A link is data to pack, not a way to
// discover a repository, even when it points back into the copy.
func hasRepositories(folder string) (bool, error) {
	children, err := os.ReadDir(folder)
	if err != nil {
		return false, err
	}
	for _, child := range children {
		if !child.IsDir() {
			continue
		}
		_, err := os.Lstat(filepath.Join(folder, child.Name(), ".git"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return err == nil, err
	}
	return false, nil
}

// keep makes the pack at path of the names in folder, unless it is there and whole.
// A new one gets its name only when it is whole.
func keep(path, folder string, names []string) error {
	if whole(path, names) == nil {
		return nil
	}
	// A tar that has outlived its program may still write to the one before.
	work := path + "." + strconv.FormatInt(time.Now().UnixNano(), 10)
	if _, err := run(strings.Join(names, "\x00"), "sh", "-c", packed, "sh", folder, work); err != nil {
		return err
	}
	if err := whole(work, names); err != nil {
		return err
	}
	return os.Rename(work, path)
}

// packed is given FOLDER PACK, and on stdin the names in FOLDER.
const packed = `cd "$1" && COPYFILE_DISABLE=1 tar --no-xattrs --no-recursion --null -cJf "$2" -T -`

// whole checks xz integrity and every name in the order given to tar. In the C
// locale both tars escape backslashes and nonprinting bytes as in Go strings
// (including octal escapes), but leave quotes literal. Do not trim the listing:
// even the final spaces of a name matter.
func whole(pack string, names []string) error {
	cmd := exec.Command("tar", "-tJf", pack)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TAR_OPTIONS=", "COPYFILE_DISABLE=1")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("list %s: %w", pack, err)
	}
	list := string(out)
	for _, want := range names {
		line, rest, found := strings.Cut(list, "\n")
		if !found {
			return fmt.Errorf("%s is missing %q", pack, want)
		}
		got, err := strconv.Unquote(`"` + strings.ReplaceAll(line, `"`, `\"`) + `"`)
		if err != nil || got != want {
			return fmt.Errorf("%s lists %q instead of %q", pack, line, want)
		}
		list = rest
	}
	if list != "" {
		return fmt.Errorf("%s has extra entries", pack)
	}
	return nil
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

// arrived is given FOLDER DAY PART. PART has arrived whole and becomes the copy of
// DAY; then seven nights stay.
const arrived = `{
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
