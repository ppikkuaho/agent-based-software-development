// Package development owns checkout identity, pinned inputs and check evidence.
package development

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gui2/internal/project"
)

type Workspace struct{ Root, Base string }

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

// TicketRoot is stable even if the runner died between checkout and
// attaching its session. Looking it up does not create the worktree.
func TicketRoot(dir, ticket string) string {
	return filepath.Join(dir, "tickets", fmt.Sprintf("%x", sha256.Sum256([]byte(ticket))))
}

// Checkout uses a separate detached worktree for each ticket. An unexpected
// existing directory is evidence to inspect, not permission to reset it.
func Checkout(p project.Project, ticket, base string) (Workspace, error) {
	dir, err := p.Operations()
	if err != nil {
		return Workspace{}, err
	}
	if ticket == "" || base == "" {
		return Workspace{}, errors.New("ticket and base required")
	}
	return checkoutAt(p.Workspace, TicketRoot(dir, ticket), base)
}

// Each review call owns a fresh detached checkout. Keep it with that
// call's evidence, never in the implementer's or steering workspace.
func ReviewRoot(evidence string) string { return filepath.Join(evidence, "checkout") }

func ReviewCheckout(p project.Project, evidence, version string) (Workspace, error) {
	return checkoutAt(p.Workspace, ReviewRoot(evidence), version)
}

func RecheckRoot(dir, decision string) string {
	return ReviewRoot(filepath.Join(dir, fmt.Sprintf("recheck-%x", sha256.Sum256([]byte(decision)))))
}

// A reviewer may need the original and corrected versions side by side.
// A repeat must not reset an edited checkout or silently show a newer tip.
func RecheckCheckout(p project.Project, decision, version string) (Workspace, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return Workspace{}, err
	}
	root := RecheckRoot(dir, decision)
	if _, err = os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return checkoutAt(p.Workspace, root, version)
	} else if err != nil {
		return Workspace{}, err
	}
	w := Workspace{root, version}
	head, err := w.Pin()
	if err != nil {
		return Workspace{}, err
	}
	if head != version {
		return Workspace{}, errors.New("recheck checkout differs from the published fix")
	}
	return w, nil
}

func checkoutAt(repository, root, base string) (Workspace, error) {
	full, err := git(repository, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return Workspace{}, err
	}
	if full != base {
		return Workspace{}, errors.New("expected full base commit")
	}
	// Forced, Git also takes a path that it still lists although the folder is
	// gone. It never takes a folder with something in it.
	if _, err = git(repository, "worktree", "add", "-f", "--detach", root, full); err != nil {
		return Workspace{}, err
	}
	return Workspace{root, full}, nil
}

// Pin refuses uncommitted inputs. All subsequent operations name the full
// object, not HEAD. Verify the base is still part of the submitted history.
func (w Workspace) Pin() (string, error) {
	root, err := git(w.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if root != w.Root {
		return "", errors.New("wrong worktree")
	}
	head, err := git(root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	if _, err = git(root, "merge-base", "--is-ancestor", w.Base, head); err != nil {
		return "", fmt.Errorf("not based on %s: %w", w.Base, err)
	}
	status, err := git(root, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", fmt.Errorf("uncommitted inputs: %s", status)
	}
	after, err := git(root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	if after != head {
		return "", errors.New("revision changed during capture")
	}
	return head, nil
}

func (w Workspace) Changes(expected string) (string, error) {
	head, err := w.Pin()
	if err != nil {
		return "", err
	}
	if head != expected || head == w.Base {
		return "", fmt.Errorf("expected a change at %s, have %s on %s", expected, head, w.Base)
	}
	diff, err := git(w.Root, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "-z", w.Base, head, "--")
	if err != nil {
		return "", err
	}
	if diff == "" {
		return "", errors.New("no changes")
	}
	return diff, nil
}

// Resolve the shell physically; macOS can have two spellings of a temp dir.
func (w Workspace) VerifyShell() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	actual, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	if actual != w.Root {
		return fmt.Errorf("expected ticket shell in %s, got %s", w.Root, actual)
	}
	return nil
}

// DiscardUnused is only for a newly created checkout whose worker never
// started. A changed head or even ignored local files require inspection.
func (w Workspace) DiscardUnused() error {
	head, err := onlyCommitted(w.Root)
	if err != nil {
		return err
	}
	if head != w.Base {
		return errors.New("unused checkout changed")
	}
	_, err = git(w.Root, "worktree", "remove", w.Root)
	return err
}

// onlyCommitted returns the commit of a worktree that holds nothing else. Git
// itself would delete ignored files with a worktree without a word.
func onlyCommitted(root string) (string, error) {
	status, err := git(root, "--no-optional-locks", "status", "--porcelain", "--ignored", "--untracked-files=normal")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", errors.New("checkout contains local files")
	}
	return git(root, "rev-parse", "--verify", "HEAD")
}

// removedRef keeps the commit of a worktree that was removed.
func removedRef(root string) string {
	return fmt.Sprintf("refs/gui2/worktrees/%x", sha256.Sum256([]byte(root)))
}

// Remove takes away a worktree that nobody needs. It stays, without an error, if
// something in it is not on main in the authority or that cannot be told.
func Remove(p project.Project, root, authority string) error {
	head, err := onlyCommitted(root)
	if err == nil {
		_, err = git(root, "--git-dir="+authority, "merge-base", "--is-ancestor", head, "refs/heads/main")
	}
	if err != nil {
		return nil
	}
	if _, err = git(p.Workspace, "update-ref", removedRef(root), head); err == nil {
		_, err = git(p.Workspace, "worktree", "remove", root)
	}
	return err
}

// Restore makes a removed worktree again, at the same commit. Any other folder
// is left as it is.
func Restore(p project.Project, root string) error {
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		return nil
	}
	head, err := git(p.Workspace, "for-each-ref", "--format=%(objectname)", removedRef(root))
	if err == nil && head != "" {
		_, err = checkoutAt(p.Workspace, root, head)
	}
	return err
}
