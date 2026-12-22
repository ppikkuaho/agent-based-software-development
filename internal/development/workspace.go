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

// A reviewer may need the original and corrected versions side by side.
// A repeat must not reset an edited checkout or silently show a newer tip.
func RecheckCheckout(p project.Project, decision, version string) (Workspace, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return Workspace{}, err
	}
	evidence := filepath.Join(dir, fmt.Sprintf("recheck-%x", sha256.Sum256([]byte(decision))))
	root := ReviewRoot(evidence)
	if _, err = os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return ReviewCheckout(p, evidence, version)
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
	if _, err = git(repository, "worktree", "add", "--detach", root, full); err != nil {
		return Workspace{}, err
	}
	return Workspace{root, full}, nil
}

// Pin refuses uncommitted inputs. All subsequent operations name the full
// object, not HEAD. Verify the base is still part of the submitted history.
func (w Workspace) Pin() (string, error) {
	return w.head(true)
}

// DraftHead checks checkout identity and ancestry without demanding clean
// inputs. A mid-edit wait is not a request to check or submit the draft.
func (w Workspace) DraftHead() (string, error) { return w.head(false) }

func (w Workspace) head(clean bool) (string, error) {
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
	if clean {
		status, err := git(root, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil {
			return "", err
		}
		if status != "" {
			return "", fmt.Errorf("uncommitted inputs: %s", status)
		}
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
	head, err := w.Pin()
	if err != nil {
		return err
	}
	if head != w.Base {
		return errors.New("unused checkout changed")
	}
	status, err := git(w.Root, "status", "--porcelain=v1", "--ignored", "--untracked-files=all")
	if err != nil {
		return err
	}
	if status != "" {
		return errors.New("unused checkout contains local files")
	}
	_, err = git(w.Root, "worktree", "remove", w.Root)
	return err
}
