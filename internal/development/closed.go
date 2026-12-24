package development

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

// Closed is a ticket's folder with a repository of its own, for an agent that
// must not see the project's. The agent owns the folder and everything in its
// repository, so nothing outside reads or writes there: Git runs in it only in a
// sandbox, and commits go in and out as bundles.
type Closed struct {
	p        project.Project
	root, at string  // at is where the folder is now: beside root while it is made
	firsts   []first // the content of root.closed
	sandbox  sessions.Sandbox
	words    []string // before each command in the sandbox
}

// first is a commit without history that stands for a real version of main.
type first struct{ Commit, Main string }

// OpenClosed gives nil for any other folder.
func OpenClosed(p project.Project, root string) (*Closed, error) {
	data, err := os.ReadFile(root + ".closed")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	c := &Closed{p: p, root: root, at: root}
	if err == nil {
		err = json.Unmarshal(data, &c.firsts)
	}
	return c, err
}

// CheckoutClosed is Checkout with a repository of its own. Its folder does not
// have the commit Base: read files of that in the project's folder.
func CheckoutClosed(p project.Project, root, base string) (Workspace, error) {
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		return Workspace{}, cmp.Or(err, fmt.Errorf("%s exists", root))
	}
	c := &Closed{p: p, root: root}
	own, err := c.standIn(base)
	if err == nil {
		_, err = output(outside(p.Workspace, "update-ref", removedRef(root), own))
	}
	if err == nil {
		err = c.make()
	}
	if err != nil {
		return Workspace{}, err
	}
	return Workspace{root, base}, nil
}

// outside is a Git command in a repository that the agent cannot write.
func outside(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	return cmd
}

func output(cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return "", fmt.Errorf("%s: %s", strings.Join(cmd.Args, " "), strings.TrimSpace(string(exit.Stderr)))
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

// Beside removedRef, which has the last commit that was handed in, these keep
// the newest of the first commits and what was submitted for the one handed in.
func newestRef(root string) string    { return removedRef(root) + ".first" }
func submittedRef(root string) string { return removedRef(root) + ".submitted" }

// standIn gives the first commit for a version of main, and makes it if there is
// none. The same version gives the same commit.
func (c *Closed) standIn(main string) (string, error) {
	parent := ""
	for _, f := range c.firsts {
		if f.Main == main {
			return f.Commit, nil
		}
		parent = f.Commit
	}
	date, err := output(outside(c.p.Workspace, "rev-list", "-1", "--no-commit-header", "--date=raw", "--format=%cd", main))
	if err != nil {
		return "", err
	}
	own, err := c.commit(main, parent, "The files of main at "+main, date, "GIT_AUTHOR_NAME=GUI 2", "GIT_AUTHOR_EMAIL=gui2@localhost",
		"GIT_COMMITTER_NAME=GUI 2", "GIT_COMMITTER_EMAIL=gui2@localhost")
	if err == nil {
		_, err = output(outside(c.p.Workspace, "update-ref", newestRef(c.root), own))
	}
	if err != nil {
		return "", err
	}
	c.firsts = append(c.firsts, first{own, main})
	data, err := json.Marshal(c.firsts)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(c.root), 0700)
	}
	if err == nil {
		err = os.WriteFile(c.root+".closed.new", data, 0600)
	}
	if err == nil {
		err = os.Rename(c.root+".closed.new", c.root+".closed")
	}
	return own, err
}

// commit makes a commit in the project's repository with the files of another.
func (c *Closed) commit(files, parent, message, date string, env ...string) (string, error) {
	cmd := outside(c.p.Workspace, "commit-tree", files+"^{tree}", "-F", "-")
	if parent != "" {
		cmd.Args = append(cmd.Args, "-p", parent)
	}
	cmd.Stdin = strings.NewReader(message)
	cmd.Env = append(append(os.Environ(), "GIT_AUTHOR_DATE=@"+date, "GIT_COMMITTER_DATE=@"+date), env...)
	return output(cmd)
}

// run runs a command in the folder, in the sandbox, and ends what it leaves
// running. The agent's settings can make Git start anything, also what never ends.
func (c *Closed) run(in io.Reader, out io.Writer, command ...string) (err error) {
	if c.words == nil {
		// By the last one two processes for a folder do not end each other's commands.
		c.sandbox = sessions.Sandbox{Write: []string{c.at}, Env: []string{"HOME=" + c.at, "GIT_CONFIG_GLOBAL=/dev/null",
			"PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", fmt.Sprintf("GUI2_PROCESS=%d", os.Getpid())}}
		if c.words, err = c.sandbox.Command(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.words[0], slices.Concat(c.words[1:], command)...)
	var said strings.Builder
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = c.at, in, out, &said, time.Second
	if err = cmd.Run(); err != nil {
		err = fmt.Errorf("%s in the sandbox: %w: %s", strings.Join(command[:2], " "), err, strings.TrimSpace(said.String()))
	}
	return errors.Join(err, c.sandbox.End())
}

// says is what a Git command in the folder prints.
func (c *Closed) says(args ...string) (string, error) {
	var out strings.Builder
	err := c.run(nil, &out, append([]string{"git"}, args...)...)
	return strings.TrimSuffix(out.String(), "\n"), err
}

// bring puts commits of the project's repository into the folder's.
func (c *Closed) bring(refs ...string) error {
	bundle, err := os.CreateTemp("", "gui2-bundle-")
	if err != nil {
		return err
	}
	defer os.Remove(bundle.Name())
	defer bundle.Close()
	cmd := outside(c.p.Workspace, append([]string{"bundle", "create", "-q", "-"}, refs...)...)
	var said strings.Builder
	cmd.Stdout, cmd.Stderr = bundle, &said
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("git bundle: %w: %s", err, said.String())
	}
	if _, err = bundle.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return c.run(bundle, nil, "git", "bundle", "unbundle", "-")
}

// make makes the folder with the last commit handed in, or else the first one.
// It gets its name when it is complete.
func (c *Closed) make() error {
	head, err := output(outside(c.p.Workspace, "rev-parse", "--verify", removedRef(c.root)))
	if err != nil {
		return err
	}
	c.at = c.root + ".new"
	if err = errors.Join(os.RemoveAll(c.at), os.Mkdir(c.at, 0700)); err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Implementer"}, {"config", "user.email", "implementer@localhost"}} {
		if _, err = c.says(args...); err != nil {
			return err
		}
	}
	if err = c.bring(removedRef(c.root), newestRef(c.root)); err == nil {
		_, err = c.says("reset", "-q", "--hard", head)
	}
	if err != nil {
		return err
	}
	return os.Rename(c.at, c.root)
}

// takeOut gives a new repository outside with what a command in the sandbox
// writes as a bundle. It is apart from the project's, so that a commit that
// names an object of that one, which the agent does not have, is refused.
// Otherwise the history could follow it.
func (c *Closed) takeOut(ref string, command ...string) (repository string, err error) {
	repository, err = os.MkdirTemp("", "gui2-closed-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(repository)
		}
	}()
	if _, err = output(outside(repository, "init", "-q")); err != nil {
		return "", err
	}
	path := filepath.Join(repository, ".git", "bundle")
	bundle, err := os.Create(path)
	if err != nil {
		return "", err
	}
	if err = errors.Join(c.run(nil, bundle, command...), bundle.Close()); err == nil {
		_, err = output(outside(repository, "-c", "fetch.fsckObjects=true", "fetch", "-q", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", path, ref+":refs/heads/out"))
	}
	return repository, err
}

// asItIs commits the files with the changes that are not committed, on no
// branch and with an index of its own.
const asItIs = `export GIT_INDEX_FILE="$(git rev-parse --absolute-git-dir)/gui2-$GUI2_PROCESS"
trap 'rm -f "$GIT_INDEX_FILE"; git update-ref -d "$0"' EXIT
git add -A && tree=$(git write-tree) && commit=$(git commit-tree -m files "$tree") && git update-ref "$0" "$commit" && git bundle create -q - "$0"`

// Files copies the files as they are, for dev run. The caller removes the copy.
func (c *Closed) Files() (string, error) {
	ref := fmt.Sprintf("refs/gui2/run-%d", os.Getpid())
	folder, err := c.takeOut(ref, "/bin/bash", "-c", asItIs, ref)
	if err == nil {
		if _, err = output(outside(folder, "checkout", "-q", "--detach", "refs/heads/out")); err != nil {
			os.RemoveAll(folder)
		}
	}
	return folder, err
}

// HandIn makes one commit of the agent's last one, on the real version of main
// that it is based on, and gives its name and what it changes. The same work
// gives the same commit.
func (c *Closed) HandIn() (revision, changed string, err error) {
	status, err := c.says("status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return "", "", err
	}
	if status != "" {
		return "", "", fmt.Errorf("uncommitted inputs: %s", status)
	}
	taken, err := c.takeOut("HEAD", "git", "bundle", "create", "-q", "-", "HEAD")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(taken)
	head, err := output(outside(taken, "rev-parse", "--verify", "refs/heads/out"))
	if err != nil {
		return "", "", err
	}
	var base first
	for _, f := range c.firsts {
		// It is also an error if the agent has not merged it.
		if _, err := output(outside(taken, "merge-base", "--is-ancestor", f.Commit, head)); err == nil {
			base = f
		}
	}
	if base.Commit == "" {
		return "", "", fmt.Errorf("not based on %s", c.firsts[0].Commit)
	}
	date, err := output(outside(taken, "rev-list", "-1", "--no-commit-header", "--date=raw", "--format=%cd", head))
	if err != nil {
		return "", "", err
	}
	messages, err := output(outside(taken, "rev-list", "--reverse", "--topo-order", "--no-commit-header", "--format=%B", base.Commit+".."+head))
	if err != nil {
		return "", "", err
	}
	if _, err = output(outside(c.p.Workspace, "fetch", "-q", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", taken, "refs/heads/out")); err != nil {
		return "", "", err
	}
	if revision, err = c.commit(head, base.Main, strings.TrimSpace(messages)+"\n", date); err != nil {
		return "", "", err
	}
	if changed, err = changes(c.p.Workspace, base.Main, revision); err != nil {
		return "", "", err
	}
	cmd := outside(c.p.Workspace, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("update %s %s\nupdate %s %s\n", removedRef(c.root), head, submittedRef(c.root), revision))
	_, err = output(cmd)
	return revision, changed, err
}

// Bring puts the files of a newer main into the folder's repository, as one more
// commit after the first, and names it.
func (c *Closed) Bring(main string) (string, error) {
	own, err := c.standIn(main)
	if err == nil && own != c.firsts[0].Commit { // That one is there.
		err = c.bring(newestRef(c.root), "^"+c.firsts[0].Commit)
	}
	return own, err
}

// remove is Remove. What was handed in is kept outside, and has to be on main.
// Everything else would be lost, so there may be nothing else.
func (c *Closed) remove(authority string) error {
	submitted, err := output(outside(c.p.Workspace, "for-each-ref", "--format=%(objectname)", submittedRef(c.root)))
	if err == nil && submitted != "" {
		_, err = output(outside(c.p.Workspace, "--git-dir="+authority, "merge-base", "--is-ancestor", submitted, "refs/heads/main"))
	}
	if err != nil {
		return nil
	}
	kept, err := output(outside(c.p.Workspace, "rev-parse", "--verify", removedRef(c.root)))
	if err != nil {
		return nil
	}
	empty := func(args ...string) bool {
		said, err := c.says(args...)
		return err == nil && said == ""
	}
	if !empty("status", "--porcelain", "--ignored", "--untracked-files=normal") ||
		!empty("rev-list", "-1", "--ignore-missing", "--all", "HEAD", "--not", kept, c.firsts[len(c.firsts)-1].Commit) {
		return nil
	}
	// The commits of a nested repository are only in it.
	files, err := c.says("ls-files", "--stage")
	if err != nil || strings.Contains("\n"+files, "\n160000 ") {
		return nil
	}
	// Renamed first, so that a removal that is cut off leaves no half folder in its place.
	gone := c.root + ".gone"
	if err = os.RemoveAll(gone); err == nil {
		err = os.Rename(c.root, gone)
	}
	if err == nil {
		err = os.RemoveAll(gone)
	}
	return err
}
