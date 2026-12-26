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
)

// Folders are clones of the projects, each with a repository of its own that takes
// from the project's what it has not itself. So nothing that Git does in a folder
// moves main. A project is the path of the repository that holds its main.
type Folders struct {
	root   string
	making sync.Mutex // Two runs can ask for the same new folder at once.
}

// New has the folders inside folder, the one that Storage gives Machines.
func New(folder string) *Folders { return &Folders{root: filepath.Join(folder, "folders")} }

// Make gives the path of the project's folder with this name. If there is none
// yet, it makes one from commit, or from the newest main if commit is empty, on
// no branch. One that is there stays as it is, whatever commit says.
func (f *Folders) Make(project, name, commit string) (string, error) {
	f.making.Lock()
	defer f.making.Unlock()
	path := f.Path(project, name)
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = lay(project, commit, filepath.Dir(path), path)
	}
	return path, err
}

// Path is where Make has the folder, also before it is there.
func (f *Folders) Path(project, name string) string {
	return filepath.Join(f.root, fmt.Sprintf("%.8x", sha256.Sum256([]byte(project))), url.PathEscape(name))
}

// Repository is the one of the folder at path, for Git's --git-dir.
func Repository(path string) string { return filepath.Join(path, ".git") }

// Forward brings the newest main into the folder at path, as origin/main, and the
// folder on to it. If Git refuses, because of commits or changes there, the folder
// stays as it is. Whatever else is in the way, an agent can work without it.
func Forward(project, path string) {
	if _, err := git(nil, "", "-C", path, "fetch", "--quiet", "--no-write-fetch-head", project, "+refs/heads/main:refs/remotes/origin/main"); err != nil {
		log.Printf("the newest main for %s: %v", path, err)
		return
	}
	// By itself Git overwrites ignored files, and may be set to stash.
	_, err := git(nil, "", "-C", path, "merge", "--quiet", "--ff-only", "--no-autostash", "--no-overwrite-ignore", "refs/remotes/origin/main")
	if err == nil {
		return
	}
	// With commits of its own a folder stays behind before every turn; that is no news.
	if _, own := git(nil, "", "-C", path, "merge-base", "--is-ancestor", "HEAD", "refs/remotes/origin/main"); own == nil {
		log.Printf("the folder %s stays behind main: %v", path, err)
	}
}

// lay makes the folder beside its place and moves it there in one step. So a
// folder in its place is whole, and none ever has to be made again over work.
func lay(project, commit, ours, path string) error {
	if commit == "" {
		commit = "main"
	}
	if err := os.MkdirAll(ours, 0o700); err != nil {
		return err
	}
	beside, err := os.MkdirTemp(ours, ".making-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(beside)
	for _, args := range [][]string{
		{"clone", "--quiet", "--shared", "--no-checkout", "--single-branch", "--branch", "main", project, "."},
		{"checkout", "--quiet", "--detach", commit},
		{"branch", "--quiet", "-D", "main"},
		{"remote", "set-url", "--push", "origin", "none"},
	} {
		if _, err := git(nil, "", append([]string{"-C", beside}, args...)...); err != nil {
			return err
		}
	}
	return os.Rename(beside, path)
}

// AsItIs gives a commit, on no branch, of the folder as it is now, also what is
// not committed, but not what Git ignores. Its parent is the folder's HEAD. It
// changes nothing in the folder: it has an index of its own, elsewhere.
func (f *Folders) AsItIs(path string) (string, error) {
	own, err := os.MkdirTemp("", "core-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(own)
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(own, "index")}
	// It begins with the folder's list, or add would leave out what is tracked and
	// also ignored. A copy of the folder's index could tell add to pass over changes.
	list, err := git(nil, "", "-C", path, "ls-files", "--stage", "-z")
	if err != nil {
		return "", err
	}
	if _, err := git(index, list, "-C", path, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	// Git gives up if a file goes away under its hands, as when the agent works on.
	for range 5 {
		if _, err = git(index, "", "-C", path, "add", "--all"); err == nil {
			break
		}
	}
	if err != nil {
		return "", err
	}
	tree, err := git(index, "", "-C", path, "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := git(nil, "", "-C", path, "commit-tree", "-p", "HEAD", "-m", "The folder as it is", strings.TrimSpace(tree))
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
	there, err := git(nil, "", "--git-dir", project, "ls-tree", commit, "project.json")
	if err != nil {
		return says, err
	}
	text := "{}"
	if there != "" {
		text, err = git(nil, "", "--git-dir", project, "cat-file", "blob", commit+":project.json")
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

// git runs one command, without hooks, and gives what it printed. A machine has no
// name for Git, so it comes along.
func git(env []string, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null",
		"-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var words strings.Builder
	cmd.Stderr = &words
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(words.String()))
	}
	return string(out), err
}
