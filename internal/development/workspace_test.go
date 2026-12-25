package development

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
)

// A removal by mistake deletes work that is nowhere else: with a worktree Git
// deletes ignored files and unmerged commits without a word.
func TestOnlyMergedWorkIsRemovedAndComesBack(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	run := func(at string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		cmd.Dir = at
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return string(out)
	}
	p := project.Project{Binding: project.Binding{Workspace: filepath.Join(dir, "project")}}
	authority := filepath.Join(dir, "authority.git")
	must(os.Mkdir(p.Workspace, 0700))
	run(p.Workspace, "init", "-q", "-b", "main")
	must(os.WriteFile(filepath.Join(p.Workspace, ".gitignore"), []byte("*.out\n"), 0600))
	run(p.Workspace, "add", ".")
	run(p.Workspace, "commit", "-qm", "first")
	run(dir, "clone", "-q", "--bare", p.Workspace, authority)
	base, err := git(p.Workspace, "rev-parse", "HEAD")
	must(err)
	place := func(name string) (string, string) {
		t.Helper()
		w, err := checkoutAt(p.Workspace, filepath.Join(dir, name), base)
		must(err)
		run(w.Root, "commit", "-qm", name, "--allow-empty")
		head, err := git(w.Root, "rev-parse", "HEAD")
		must(err)
		return w.Root, head
	}
	there := func(root string) bool {
		_, err := os.Lstat(root)
		return err == nil
	}

	unmerged, _ := place("unmerged")
	merged, head := place("merged")
	run(merged, "push", "-q", authority, "HEAD:main")
	ignored := filepath.Join(merged, "x.out")
	must(os.WriteFile(ignored, nil, 0600))
	for _, root := range []string{unmerged, merged} {
		if stays, err := Remove(p, root, authority); err != nil || stays || !there(root) {
			t.Fatal("work was lost", root, err)
		}
	}
	must(os.Remove(ignored))
	if _, err = Remove(p, merged, authority); err != nil || there(merged) {
		t.Fatal("it stays", err)
	}
	// Only the reference keeps the commit now.
	run(p.Workspace, "reflog", "expire", "--expire=now", "--all")
	run(p.Workspace, "gc", "-q", "--prune=now")
	must(Restore(p, merged))
	if back, err := onlyCommitted(merged); err != nil || back != head {
		t.Fatal("not the same worktree", back, err)
	}
}

// halfWritten gives a small repository with a worktree, and the file of that
// worktree's entry that another start can leave empty for a moment.
func halfWritten(t *testing.T) (w Workspace, repository, commondir string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository = filepath.Join(dir, "project")
	for _, args := range [][]string{{"init", "-q", repository}, {"-C", repository, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "first", "--allow-empty"},
		{"-C", repository, "worktree", "add", "-q", "--detach", filepath.Join(dir, "other")}} {
		if _, err = git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	base, err := git(repository, "rev-parse", "HEAD")
	if err == nil {
		w, err = checkoutAt(repository, filepath.Join(dir, "own"), base)
	}
	commondir = filepath.Join(repository, ".git", "worktrees", "other", "commondir")
	if err == nil {
		err = os.Truncate(commondir, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	return w, repository, commondir
}

// Without another try, a start fails because another one is just writing.
func TestAddWaitsForAHalfWrittenEntry(t *testing.T) {
	t.Parallel()
	w, repository, commondir := halfWritten(t)
	root := w.Root + "-new"
	if _, err := checkoutAt(repository, root, w.Base); err == nil || !strings.Contains(err.Error(), "commondir") {
		t.Fatal("an entry that stays half written", err)
	}
	time.AfterFunc(100*time.Millisecond, func() { os.WriteFile(commondir, []byte("../..\n"), 0600) })
	if _, err := checkoutAt(repository, root, w.Base); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(w.Root+"-full", "kept")
	if err := errors.Join(os.Mkdir(filepath.Dir(kept), 0700), os.WriteFile(kept, []byte("work"), 0600)); err != nil {
		t.Fatal(err)
	}
	if _, err := checkoutAt(repository, filepath.Dir(kept), w.Base); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal("a folder with something in it was taken", err)
	}
	if text, err := os.ReadFile(kept); err != nil || string(text) != "work" {
		t.Fatal("the folder was changed", err)
	}
}

// A later try can fail for another reason, which must not hide the first.
func TestGitAgainGivesTheFirstOfThreeErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := GitAgain(dir, "-c", "alias.try=!echo x >> tries; echo try $(grep -c x tries) >&2; exit 1", "try")
	if err == nil || !strings.Contains(err.Error(), "try 1") {
		t.Fatal("not the first error", err)
	}
	if tries, err := os.ReadFile(filepath.Join(dir, "tries")); err != nil || string(tries) != "x\nx\nx\n" {
		t.Fatalf("not three tries: %q %v", tries, err)
	}
}

// The same for a removal, which must also leave everything there if it fails.
func TestRemoveWaitsForAHalfWrittenEntry(t *testing.T) {
	t.Parallel()
	w, _, commondir := halfWritten(t)
	if err := w.DiscardUnused(); err == nil || !strings.Contains(err.Error(), "commondir") {
		t.Fatal("an entry that stays half written", err)
	}
	if head, err := onlyCommitted(w.Root); err != nil || head != w.Base {
		t.Fatal("the failed removal changed the worktree", head, err)
	}
	time.AfterFunc(100*time.Millisecond, func() { os.WriteFile(commondir, []byte("../..\n"), 0600) })
	if err := w.DiscardUnused(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(w.Root); !os.IsNotExist(err) {
		t.Fatal("it stays", err)
	}
}
