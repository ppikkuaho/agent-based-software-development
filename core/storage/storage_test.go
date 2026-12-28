package storage_test

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"core/number"
	"core/storage"
)

type item struct{ Text string }

var (
	items = storage.Of[item]("tracker", "item")
	runs  = storage.Of[string]("machines", "run")
)

func open(t *testing.T, folder string) *storage.Store {
	t.Helper()
	s, err := storage.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func act(t *testing.T, s *storage.Store, do func(a *storage.Act)) {
	t.Helper()
	if err := s.Act(func(a *storage.Act) error { do(a); return nil }); err != nil {
		t.Fatal(err)
	}
}

// An act is recorded whole or not at all.
func TestActThatFailsLeavesNothing(t *testing.T) {
	s := open(t, t.TempDir())
	defer s.Close()
	ran := make(chan string, 2)
	refused := errors.New("refused")
	err := s.Act(func(a *storage.Act) error {
		items.Put(a, 1, item{"one"})
		runs.Put(a, 1, "one")
		a.After(func() { ran <- "the act that failed" })
		return refused
	})
	if err != refused {
		t.Errorf("the caller got %v, not the error of its act", err)
	}
	act(t, s, func(a *storage.Act) {
		if i, r := items.All(a), runs.All(a); len(i)+len(r) != 0 {
			t.Errorf("the act that failed left %v and %v", i, r)
		}
		a.After(func() { ran <- "the act that was recorded" })
	})
	if who := <-ran; who != "the act that was recorded" {
		t.Errorf("After ran of %s", who)
	}
	select {
	case who := <-ran:
		t.Errorf("After ran also of %s", who)
	case <-time.After(50 * time.Millisecond):
	}
}

// Nothing gets lost when the program ends and starts again.
func TestRecordsAreThereAfterRestart(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	var before []number.N
	act(t, s, func(a *storage.Act) {
		before = append(before, a.Number(), a.Number())
		items.Put(a, before[0], item{"old"})
		items.Put(a, before[1], item{"young"})
	})
	act(t, s, func(a *storage.Act) { items.Put(a, before[0], item{"old, changed"}) })
	s.Close()

	s = open(t, folder)
	defer s.Close()
	act(t, s, func(a *storage.Act) {
		if all := items.All(a); !slices.Equal(all, []item{{"old, changed"}, {"young"}}) {
			t.Errorf("All after the restart: %v", all)
		}
		if one, ok := items.Get(a, before[1]); !ok || one.Text != "young" {
			t.Errorf("Get after the restart: %v, %v", one, ok)
		}
		if n := a.Number(); before[0] >= before[1] || n <= before[1] {
			t.Errorf("Number gave %v, and %d after the restart", before, n)
		}
	})
}

// A Selection gives what All gives with the condition behind it, whatever has happened: a
// record that it leaves out would be work that stands still, and nobody would notice.
func TestSelectionIsAllWithTheConditionBehind(t *testing.T) {
	type work struct {
		N         int
		Open, Big bool
		Unkept    bool `json:"-"`
	}
	type workBefore struct { // as a version before writes it, to the same drawer
		N    int
		Open bool
	}
	all, before := storage.Of[work]("machines", "work"), storage.Of[workBefore]("machines", "work")
	conditions := []func(x work) bool{
		func(x work) bool { return x.Open || x.Unkept },
		func(x work) bool { return x.Big },
	}
	var selections []*storage.Selection[work]
	for _, fits := range conditions {
		selections = append(selections, all.Where(fits))
	}
	random := rand.New(rand.NewPCG(1, 2))
	one := func(of int) bool { return random.IntN(of) == 0 }
	step := 0
	compare := func(a *storage.Act) {
		for i, fits := range conditions {
			want := slices.DeleteFunc(all.All(a), func(x work) bool { return !fits(x) })
			if got := selections[i].All(a); !slices.Equal(got, want) {
				t.Fatalf("step %d, condition %d: %v, not %v", step, i, got, want)
			}
		}
	}
	change := func(a *storage.Act) { // a new one, or one that ends, comes back or stays as it is
		n := len(all.All(a)) + 1
		if n > 1 && !one(3) {
			n = 1 + random.IntN(n-1)
		}
		if one(4) {
			before.Put(a, n, workBefore{n, one(2)})
		} else {
			all.Put(a, n, work{n, one(2), one(2), one(2)})
		}
	}
	folders := []string{t.TempDir(), t.TempDir()}
	homes := []*storage.Store{open(t, folders[0]), open(t, folders[1])}
	defer func() { homes[0].Close(); homes[1].Close() }()
	refused := errors.New("refused")
	for ; step < 300; step++ {
		i := random.IntN(2)
		if one(8) {
			homes[i].Close()
			homes[i] = open(t, folders[i])
		}
		var end error
		if one(3) {
			end = refused
		}
		err := homes[i].Act(func(a *storage.Act) error {
			for range 1 + random.IntN(3) {
				if one(2) {
					compare(a)
				}
				change(a)
			}
			return end
		})
		if err != end {
			t.Fatalf("step %d: the act gave %v, not %v", step, err, end)
		}
		act(t, homes[i], compare)
	}
}

// Two programs never share the records.
func TestSecondOpenWaitsForClose(t *testing.T) {
	folder := t.TempDir()
	first := open(t, folder)
	opened := make(chan error, 1)
	go func() {
		second, err := storage.Open(folder)
		if err == nil {
			second.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		t.Fatalf("the second Open did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	first.Close()
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
}

// What a previous try left beside the file must not change its text or rights.
func TestReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "current")
	mask := syscall.Umask(0027)
	defer syscall.Umask(mask)
	check := func(text string, mode fs.FileMode) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != text || info.Mode().Perm() != mode {
			t.Errorf("got %q with mode %04o, want %q with %04o", got, info.Mode().Perm(), text, mode)
		}
	}
	if err := storage.Replace(path, "first\n", 0666); err != nil {
		t.Fatal(err)
	}
	check("first\n", 0640)

	if err := os.WriteFile(path+".new", []byte("unfinished"), 0777); err != nil {
		t.Fatal(err)
	}
	if err := storage.Replace(path, "next", 0600); err != nil {
		t.Fatal(err)
	}
	check("next", 0600)
	if _, err := os.Lstat(path + ".new"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("after replacement .new should be gone: %v", err)
	}

	if err := os.Mkdir(path+".new", 0700); err != nil {
		t.Fatal(err)
	}
	if err := storage.Replace(path, "last", 0644); err == nil {
		t.Error("Replace succeeded with a folder in the way")
	}
	check("next", 0600)
}

// One can go on from a copy that was made while everybody worked, and nothing is
// missing in it.
func TestCopyMadeWhileActsGoOn(t *testing.T) {
	home, err := os.MkdirTemp("", "home") // short, for the path of the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	s := open(t, home)
	defer s.Close()

	// The home has records but has not given out its first number yet.
	act(t, s, func(a *storage.Act) { items.Put(a, 0, item{"before"}) })
	first, records := filepath.Join(t.TempDir(), "copy"), t.TempDir()
	if err := errors.Join(s.Copy(first), s.CopyRecords(filepath.Join(records, "records.db"))); err != nil {
		t.Fatal(err)
	}
	checkRecords(t, first, 0)
	checkRecords(t, records, 0)

	s.Folder("housekeeping")
	copied := []string{"projects.json", "agents/top.txt", "agents/crew/builder-1/cache/work.txt", "later/new/file", ".git/work.lock"}
	left := []string{"machines/cache/go/made", "housekeeping/cache/made"}
	for _, name := range slices.Concat(copied, left) {
		path := filepath.Join(home, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(name), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	socket, err := net.Listen("unix", filepath.Join(home, "agents/crew/sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	git := func(args ...string) string {
		t.Helper()
		args = append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	work := t.TempDir()
	git("init", "-q", "-b", "main", work)
	for _, name := range []string{"same", "gone", "edited", "dir/s p\n\"q\"", "moved/in", "unseen", "crlf"} {
		write(t, filepath.Join(work, name), name+"\n")
	}
	write(t, filepath.Join(work, ".gitignore"), "ignored\n")
	write(t, filepath.Join(work, ".gitattributes"), "crlf text\n")
	if err := errors.Join(os.Symlink("same", filepath.Join(work, "link")), os.Chmod(filepath.Join(work, "same"), 0755)); err != nil {
		t.Fatal(err)
	}
	git("-C", work, "add", ".")
	git("-C", work, "commit", "-q", "-m", "one")
	tip := git("-C", work, "rev-parse", "HEAD")
	// Like a project before Git packs its branches for the first time.
	for _, name := range []string{"first.git", "quiet.git"} {
		project := filepath.Join(home, "projects", name)
		git("init", "-q", "--bare", "-b", "main", project)
		git("-C", project, "fetch", "-q", work, "refs/heads/main:refs/heads/main")
		if _, err := os.Stat(filepath.Join(project, "packed-refs")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s should have only loose branches: %v", project, err)
		}
	}
	git("clone", "-q", "--bare", work, filepath.Join(home, "projects/p.git"))

	// The work goes on in the copy's worst moments, in a clone that borrows objects and in what it borrows from:
	// the cp of the test commits before each real one of a repository's branches or objects. If one cp takes the
	// clone whole, its branches come last. After packed-refs it packs the branches, and after the lender's objects
	// the clone gives its own away.
	lender, clone := filepath.Join(home, "projects/p.git"), filepath.Join(home, "machines/folders/p/one")
	git("-C", lender, "branch", "early")
	git("clone", "-q", "--shared", lender, clone)
	git("-C", clone, "branch", "early")
	agentsWork(t, home, lender, git)
	bare, shared := "projects/quiet.git", "machines/folders/q/work"
	next := git("-C", filepath.Join(home, bare), "commit-tree", "main^{tree}", "-p", "main", "-m", "next")
	holdRef(t, filepath.Join(home, bare), "refs/heads/main", next)
	holdRef(t, filepath.Join(home, shared), "refs/remotes/origin/main", "HEAD")
	locks := []string{bare + "/config.lock", shared + "/.git/index.lock"}
	for _, lock := range locks {
		write(t, filepath.Join(home, lock), "busy")
	}
	folders := listing(t, filepath.Join(home, "machines/folders"))
	tools := t.TempDir()
	real, err := exec.LookPath("cp")
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case $* in */folders/q/*) exec "` + real + `" "$@";; esac # nobody works there meanwhile
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@localhost GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@localhost
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=maintenance.auto GIT_CONFIG_VALUE_0=false # or a lock of Git goes while cp reads it
L="` + lender + `" C="` + clone + `" T="` + filepath.Join(home, "housekeeping/cache/copy") + `/machines/folders/p/one/.git"
work() { (
	c=$(git -C "$L" commit-tree "main^{tree}" -p main -m more) && git -C "$L" update-ref refs/heads/main $c &&
	git -C "$C" fetch -q && git -C "$C" update-ref refs/heads/theirs origin/main && git -C "$C" commit -q --allow-empty -m mine
) > "` + tools + `/words" 2>&1 || { cat "` + tools + `/words" >&2; exit 9; }; }
case $2 in "$C"/.git/HEAD | "$C"/.git/*refs | "$C"/.git/objects | "$L"/HEAD | "$L"/*refs | "$L"/objects) work;; esac
# First publication in first.git and a later one in the lender, after Copy listed the names.
case $2 in */projects/first.git/refs | "$L"/refs) git -C "${2%/refs}" pack-refs --all || exit 9;; esac
test -e "$T"; new=$?
"` + real + `" "$@"; exit=$?
if test $new = 1 && test -e "$T/refs"; then work; "` + real + `" -Rp "$C/.git/refs/." "$T/refs"; fi
case $* in
*one/.git/packed-refs*) git -C "$C" pack-refs --all;;
*p.git/objects*) git -C "$C" push -q "$L" HEAD:refs/heads/given; git -C "$L" repack -adq; git -C "$C" prune-packed -q;;
esac
exit $exit
`
	if err := os.WriteFile(filepath.Join(tools, "cp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))

	var before number.N
	act(t, s, func(a *storage.Act) {
		before = a.Number()
		if before != 1 {
			t.Errorf("the home starts at %d, not 1", before)
		}
		items.Put(a, before, item{"before"})
	})
	stop, stopped, meanwhile := make(chan bool), make(chan bool), number.N(0)
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				s.Act(func(a *storage.Act) error { runs.Put(a, a.Number(), "meanwhile"); return nil })
				meanwhile++
				time.Sleep(time.Millisecond) // the copy needs the disk too
			}
		}
	}()
	to, alone := filepath.Join(home, "housekeeping/cache/copy"), t.TempDir()
	err = errors.Join(s.Copy(to), s.CopyRecords(filepath.Join(alone, "records.db")))
	close(stop)
	<-stopped
	if err != nil {
		t.Fatal(err)
	}

	checkRecords(t, to, before)
	checkRecords(t, alone, before)
	act(t, s, func(a *storage.Act) {
		if n := a.Number(); n != before+meanwhile+1 {
			t.Errorf("the home itself counts on at %d, after %d and %d more", n, before, meanwhile)
		}
	})
	for _, name := range copied {
		if text, err := os.ReadFile(filepath.Join(to, name)); err != nil || string(text) != name {
			t.Errorf("%s in the copy: %q, %v", name, text, err)
		}
	}
	for _, name := range []string{"machines/cache", "housekeeping/cache"} {
		if _, err := os.Stat(filepath.Join(to, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is in the copy: %v", name, err)
		}
	}
	for _, lock := range append(locks, bare+"/refs/heads/main.lock", shared+"/.git/refs/remotes/origin/main.lock") {
		if _, err := os.Lstat(filepath.Join(home, lock)); err != nil {
			t.Error(err)
		}
		if _, err := os.Lstat(filepath.Join(to, lock)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Git's lock %s in the copy: %v", lock, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "projects/first.git/packed-refs")); err != nil {
		t.Fatal(err)
	}
	git("-C", lender, "rev-parse", "--verify", "main~5") // there were commits meanwhile
	// Neither restored clone should be able to borrow missing objects from the home.
	for _, folder := range []string{"machines/folders/p/one", shared} {
		write(t, filepath.Join(to, folder, ".git/objects/info/alternates"), filepath.Join(to, "projects/p.git/objects")+"\n")
	}
	comesBack(t, home, to, folders)
	git("-C", filepath.Join(to, "projects/p.git"), "rev-parse", "--verify", "main^{commit}")
	for _, r := range []struct{ folder, branch string }{
		{"projects/first.git", "main"}, {bare, "main"}, {"projects/p.git", "early"},
		{"machines/folders/p/one", "early"}, {shared, "origin/main"},
	} {
		path := filepath.Join(to, r.folder)
		git("-C", path, "fsck", "--connectivity-only")
		if got := git("-C", path, "rev-parse", "--verify", r.branch+"^{commit}"); got != tip {
			t.Errorf("%s in %s is %s, not %s", r.branch, path, got, tip)
		}
	}
	git("-C", filepath.Join(to, bare), "update-ref", "refs/heads/main", next, tip)
	git("-C", filepath.Join(to, shared), "update-ref", "refs/remotes/origin/main", "HEAD", tip)
}

func checkRecords(t *testing.T, folder string, before number.N) {
	t.Helper()
	c := open(t, folder)
	defer c.Close()
	act(t, c, func(a *storage.Act) {
		if one, ok := items.Get(a, before); !ok || one.Text != "before" {
			t.Errorf("the record in the copy: %v, %v", one, ok)
		}
		want := before + number.N(len(runs.All(a))) + 100001
		if n := a.Number(); n != want {
			t.Errorf("%s gives %d, not %d", folder, n, want)
		}
	})
}

// holdRef keeps Git's locks in place until the copy has been tried.
func holdRef(t *testing.T, folder, ref, to string) {
	t.Helper()
	cmd := exec.Command("git", "-C", folder, "update-ref", "--stdin")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(in.Close(), cmd.Wait()); err != nil {
			t.Error(err)
		}
	})
	if _, err := fmt.Fprintf(in, "update %s %s\nprepare\n", ref, to); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "prepare: ok\n" {
		t.Fatalf("prepare %s: %q, %v", ref, line, err)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600)); err != nil {
		t.Fatal(err)
	}
}

// agentsWork makes the folders q/work, with every kind of change, q/set, where a
// setting names a program, and q/broken, which Git does not understand. Links lead
// out of q/work and to it.
func agentsWork(t *testing.T, home, lender string, git func(...string) string) {
	t.Helper()
	of := func(name string) string { return filepath.Join(home, "machines/folders/q", name) }
	for _, name := range []string{"work", "set", "broken"} {
		git("clone", "-q", "--shared", lender, of(name))
	}
	write(t, of("work/edited"), "EDITED\n") // as long as before
	write(t, of("work/crlf"), "crlf\r\n")   // to Git unchanged
	write(t, of("work/deep/refs/heads/main.lock"), "work")
	write(t, of("work/new"), "new")
	write(t, of("work/ignored"), "ignored")
	write(t, of("work/only here"), "only here")
	git("-C", of("work"), "add", "only here")
	git("-C", of("work"), "commit", "-q", "-m", "only here")
	git("-C", of("work"), "update-index", "--assume-unchanged", "unseen")
	git("init", "-q", of("work/inner"))
	write(t, of("work/inner/file"), "inner")
	git("-C", of("work/inner"), "add", ".")
	git("-C", of("work/inner"), "commit", "-q", "-m", "inner")
	write(t, of("set/.git/ran.sh"), "#!/bin/sh\ntouch '"+of("set/.git/ran")+"'\n")
	git("-C", of("set"), "config", "core.fsmonitor", "sh '"+of("set/.git/ran.sh")+"'")
	write(t, of("broken/.git/index"), "no index")
	outside := filepath.Join(home, "agents/outside")
	write(t, filepath.Join(outside, "in"), "moved/in\n") // the same as Git has at moved/in
	if err := errors.Join(os.Remove(of("work/gone")), os.RemoveAll(of("work/moved")), os.Symlink(outside, of("work/moved")),
		os.Symlink(of(""), filepath.Join(home, "machines/folders/linked"))); err != nil {
		t.Fatal(err)
	}
}

// listing is every file and link below folder, but those of Git, and what is in it.
func listing(t *testing.T, folder string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		text, err := os.Readlink(path)
		if info.Mode().IsRegular() {
			var bytes []byte
			bytes, err = os.ReadFile(path)
			text = string(bytes)
		}
		name, _ := filepath.Rel(folder, path)
		all[name] = info.Mode().Type().String() + fmt.Sprint(info.Mode()&0100) + text
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// comesBack sees that the copy in to lacks what Git can lay out again and nothing
// else, that the home has all of it still, and that the commands at the head of
// keep.sh bring it back.
func comesBack(t *testing.T, home, to string, before map[string]string) {
	t.Helper()
	folders := filepath.Join(to, "machines/folders")
	if now := listing(t, filepath.Join(home, "machines/folders")); !maps.Equal(now, before) {
		t.Errorf("the home itself has changed: %q, and before %q", now, before)
	}
	want := maps.Clone(before)
	for _, name := range []string{"same", "link", "dir/s p\n\"q\"", ".gitignore", ".gitattributes"} {
		delete(want, "q/work/"+name)
	}
	for name := range before {
		if strings.HasPrefix(name, "p/one/") {
			delete(want, name)
		}
	}
	if got := listing(t, folders); !maps.Equal(got, want) {
		t.Errorf("the copy has %q, not %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(home, "machines/folders/q/set/.git/ran")); err == nil {
		t.Error("a program that a folder names was started")
	}
	script, err := os.ReadFile("../housekeeping/keep.sh")
	if err != nil {
		t.Fatal(err)
	}
	var commands []string
	for line := range strings.Lines(string(script)) {
		if command, is := strings.CutPrefix(line, "#     find "); is {
			commands = append(commands, "find "+command)
		}
	}
	if len(commands) != 3 {
		t.Fatalf("keep.sh has not two commands that put files back and one that looks, but %q", commands)
	}
	put := exec.Command("sh", "-c", strings.Join(commands, ""))
	put.Dir = to
	// The copy lies elsewhere, so the project is named to Git.
	put.Env = append(os.Environ(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(to, "projects/p.git/objects"))
	if out, err := put.CombinedOutput(); err != nil || len(out) != 0 {
		t.Errorf("putting the files back: %v: %s", err, out)
	}
	if got := listing(t, folders); !maps.Equal(got, before) {
		t.Errorf("put back there is %q, and before %q", got, before)
	}
}
