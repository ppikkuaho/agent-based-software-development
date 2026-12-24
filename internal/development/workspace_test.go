package development

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gui2/internal/project"
)

// A removal by mistake deletes work that is nowhere else: with a worktree Git
// deletes ignored files and unmerged commits without a word.
func TestOnlyMergedWorkIsRemovedAndComesBack(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	check(err)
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
	check(os.Mkdir(p.Workspace, 0700))
	run(p.Workspace, "init", "-q", "-b", "main")
	check(os.WriteFile(filepath.Join(p.Workspace, ".gitignore"), []byte("*.out\n"), 0600))
	run(p.Workspace, "add", ".")
	run(p.Workspace, "commit", "-qm", "first")
	run(dir, "clone", "-q", "--bare", p.Workspace, authority)
	base, err := git(p.Workspace, "rev-parse", "HEAD")
	check(err)
	place := func(name string) (string, string) {
		t.Helper()
		w, err := checkoutAt(p.Workspace, filepath.Join(dir, name), base)
		check(err)
		run(w.Root, "commit", "-qm", name, "--allow-empty")
		head, err := git(w.Root, "rev-parse", "HEAD")
		check(err)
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
	check(os.WriteFile(ignored, nil, 0600))
	for _, root := range []string{unmerged, merged} {
		if err = Remove(p, root, authority); err != nil || !there(root) {
			t.Fatal("work was lost", root, err)
		}
	}
	check(os.Remove(ignored))
	if err = Remove(p, merged, authority); err != nil || there(merged) {
		t.Fatal("it stays", err)
	}
	// Only the reference keeps the commit now.
	run(p.Workspace, "reflog", "expire", "--expire=now", "--all")
	run(p.Workspace, "gc", "-q", "--prune=now")
	check(Restore(p, merged))
	if back, err := onlyCommitted(merged); err != nil || back != head {
		t.Fatal("not the same worktree", back, err)
	}
}
