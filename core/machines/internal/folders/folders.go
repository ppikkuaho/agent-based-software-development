// Package folders is all that Machines asks of Git: folders to work in, made from
// a project's repository, and commits of what is in them. Nobody else knows where
// a folder lies.
package folders

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"core/machines/internal/box"
)

// Folders are clones of the projects, each with a repository of its own that takes
// from the project's what it has not itself. So nothing that Git does in a folder
// moves main. A project is the path of the repository that holds its main.
//
// An agent can write the settings of its folder, and they can name programs that Git
// starts. So each Git that reads them runs behind words, those of the agent's box.
type Folders struct {
	root, kept string
	making     sync.Mutex // Two runs can ask for the same new one at once.
}

// New has the folders inside folder, the one that Storage gives Machines.
func New(folder string) *Folders {
	return &Folders{root: filepath.Join(folder, "folders"), kept: filepath.Join(folder, "cache", "kept")}
}

// Make gives the path of the project's folder with this name. If there is none
// yet, it makes one from commit, or from the newest main if commit is empty, on
// no branch. One that is there stays as it is, whatever commit says.
func (f *Folders) Make(project, name, commit string) (string, error) {
	if commit == "" {
		commit = "main"
	}
	path := f.Path(project, name)
	return path, f.once(path,
		[]string{"clone", "--quiet", "--shared", "--no-checkout", "--single-branch", "--branch", "main", project, "."},
		[]string{"checkout", "--quiet", "--detach", commit},
		[]string{"branch", "--quiet", "-D", "main"},
		[]string{"remote", "set-url", "--push", "origin", "none"})
}

// once has Git make path with these steps, if it is not there: beside its place, and
// moved there in one step. So what is in its place is whole, and never made again over work.
func (f *Folders) once(path string, steps ...[]string) error {
	f.making.Lock()
	defer f.making.Unlock()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ours := filepath.Dir(path)
	if err := os.MkdirAll(ours, 0o700); err != nil {
		return err
	}
	beside, err := os.MkdirTemp(ours, ".making-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(beside)
	for _, args := range steps {
		if _, err := git(append([]string{"-C", beside}, args...)...); err != nil {
			return err
		}
	}
	return os.Rename(beside, path)
}

// Path is where Make has the folder, also before it is there.
func (f *Folders) Path(project, name string) string {
	return filepath.Join(f.root, short(project), url.PathEscape(name))
}

func short(project string) string { return fmt.Sprintf("%.8x", sha256.Sum256([]byte(project))) }

// Kept gives a repository that has the commit of the folder at path, for Git's --git-dir.
// No agent can write it, so nothing in it names a program. It is not the project's: Git
// throws away in time what no branch names, and the folders borrow from there.
func (f *Folders) Kept(project, path, commit string, words []string) (string, error) {
	kept := filepath.Join(f.kept, short(project)+".git")
	if err := f.once(kept, []string{"clone", "--quiet", "--bare", "--shared", "--single-branch", "--branch", "main", project, "."}); err != nil {
		return "", err
	}
	if _, err := git("--git-dir", kept, "cat-file", "-e", commit+"^{commit}"); err == nil {
		return kept, nil
	}
	// As one pack: loose files could be broken off behind the commit, and it would count as there.
	// The strategy gc tidies after 50 packs, that of a newer Git at almost every copy.
	_, err := git("--git-dir", kept, "-c", "fetch.unpackLimit=1", "-c", "maintenance.strategy=gc", "-c", "protocol.version=2", "fetch", "--quiet", "--no-tags",
		"--no-write-fetch-head", "--upload-pack", box.Quoted(append(words[:len(words):len(words)], "git-upload-pack")...), path, commit)
	return kept, err
}

// Forward brings the newest main into the folder at path, as origin/main, and the
// folder on to it. If Git refuses, because of commits or changes there, the folder
// stays as it is. Whatever else is in the way, an agent can work without it.
func Forward(project, path string, words []string) {
	in := func(args ...string) (string, error) {
		return run(words, nil, "", append([]string{"-C", path}, args...)...)
	}
	if _, err := in("fetch", "--quiet", "--no-write-fetch-head", project, "+refs/heads/main:refs/remotes/origin/main"); err != nil {
		log.Printf("the newest main for %s: %v", path, err)
		return
	}
	// By itself Git overwrites ignored files, and may be set to stash.
	_, err := in("merge", "--quiet", "--ff-only", "--no-autostash", "--no-overwrite-ignore", "refs/remotes/origin/main")
	if err == nil {
		return
	}
	// With commits of its own a folder stays behind before every turn; that is no news.
	if _, own := in("merge-base", "--is-ancestor", "HEAD", "refs/remotes/origin/main"); own == nil {
		log.Printf("the folder %s stays behind main: %v", path, err)
	}
}

// AsItIs gives a commit, on no branch, of the folder as it is now, also what is
// not committed, but not what Git ignores. Its parent is the folder's HEAD. It
// changes nothing in the folder: it has an index of its own, elsewhere.
func (f *Folders) AsItIs(path string, words []string) (string, error) {
	in := func(env []string, stdin string, args ...string) (string, error) {
		return run(words, env, stdin, append([]string{"-C", path}, args...)...)
	}
	own, err := os.MkdirTemp("", "core-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(own)
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(own, "index")}
	// It begins with the folder's list, or add would leave out what is tracked and
	// also ignored. A copy of the folder's index could tell add to pass over changes.
	list, err := in(nil, "", "ls-files", "--stage", "-z")
	if err != nil {
		return "", err
	}
	if _, err := in(index, list, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	// Git gives up if a file goes away under its hands, as when the agent works on.
	for range 5 {
		if _, err = in(index, "", "add", "--all"); err == nil {
			break
		}
	}
	if err != nil {
		return "", err
	}
	tree, err := in(index, "", "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := in(nil, "", "commit-tree", "-p", "HEAD", "-m", "The folder as it is", strings.TrimSpace(tree))
	return strings.TrimSpace(commit), err
}

// Settings are what the project.json of a commit says of a run. A file that is not
// there is like one that names nothing.
type Settings struct {
	Prepare string // the command that makes a machine ready for the project, or empty
	Limit   int    // after so many seconds a run is ended; never 0, so that none runs for ever
	On      string // the kind of machine for checks, one of kinds
}

// kinds are the words for On. Empty is any machine.
var kinds = []string{"", "linux", "mac"}

func (f *Folders) Settings(project, commit string) (says Settings, err error) {
	// Git ends with the same number for every failure of cat-file, also for a missing file.
	there, err := git("--git-dir", project, "ls-tree", commit, "project.json")
	if err != nil {
		return says, err
	}
	text := "{}"
	if there != "" {
		text, err = git("--git-dir", project, "cat-file", "blob", commit+":project.json")
	}
	if err == nil {
		err = json.Unmarshal([]byte(text), &says)
	}
	if err == nil && !slices.Contains(kinds, says.On) { // No machine would ever be of that kind.
		err = fmt.Errorf(`"on" is %q, not one of %q`, says.On, kinds)
	}
	if says.Limit <= 0 { // To the holder 0 is no limit, and less than 0 a hundred years.
		says.Limit = 300
	}
	if err != nil {
		err = fmt.Errorf("project.json of %s: %w", commit, err)
	}
	return says, err
}

// git runs one command where no agent can write, and gives what it printed.
func git(args ...string) (string, error) { return run(nil, nil, "", args...) }

// run runs Git behind the words, without hooks, and gives what it printed. Git waits for
// its own tidying: in the background that loses its lock, and piles up.
// A machine has no name for Git, so it comes along. A program that a folder's settings name gets the
// environment too, and in that of core can be logins of the user.
func run(words, env []string, stdin string, args ...string) (string, error) {
	line := slices.Concat(words, []string{"git", "-c", "core.hooksPath=/dev/null", "-c", "maintenance.autoDetach=false",
		"-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost"}, args)
	cmd := exec.Command(line[0], line[1:]...)
	for _, name := range []string{"HOME", "PATH", "TMPDIR"} {
		if value, set := os.LookupEnv(name); set {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var said strings.Builder
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(said.String()))
	}
	return string(out), err
}
