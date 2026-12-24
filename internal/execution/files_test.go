package execution_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/execution"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// Agents are told that these files are there in full, and work from them. An old
// version, or a missing one without a word, would mislead them, and a wrong path
// must not hold up the ticket. No other test reads what follows an assignment.
func TestFilesFollowTheAssignment(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", home)
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "test", filepath.Join(home, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	plain := worktest.Production(t, p, s, 1)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=f", "-c", "user.email=f@example.invalid"}, args...)...)
		cmd.Dir = p.Workspace
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(page string) string {
		t.Helper()
		must(os.WriteFile(filepath.Join(p.Workspace, "docs", "principles.md"), []byte(page), 0600))
		must(os.WriteFile(filepath.Join(p.Workspace, "picture"), []byte("a\x00b"), 0600))
		git("add", "docs", "picture")
		git("commit", "-q", "-m", "page")
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "bare")
	bare := git("rev-parse", "HEAD")
	bin := t.TempDir()
	models := filepath.Join(bin, "models")
	must(os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	for _, name := range []string{"gui2-freehand", "dev"} { // It ends without a word, so its input is all there is.
		must(os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \"$2\" >> '"+models+"'\n"), 0700))
	}
	r := execution.Runner{Project: p, Bin: bin, Main: merging.Merger{Workspace: p.Workspace, Authority: p.Workspace}, Settings: execution.Settings{Home: home}}
	planner := project.Session{Home: home, ID: "planner"}
	dir, err := p.Operations()
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Models":[{"Model":"small"}]}`), 0600))
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "T", Title: "t", Reason: "r", Goal: "g", Boundaries: "b", Sources: "s", Acceptance: "a", Verification: "v",
		Model: "small", Files: []string{"docs/principles.md", "gone.md", "docs", "picture"}})
	must(err)
	ends := func(folder, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(folder, "order.txt"))
		must(err)
		if _, after, _ := strings.Cut(string(data), "\n}"); after != want {
			t.Fatalf("after the order: %q, want %q", after, want)
		}
	}
	block := func(page string) string {
		return "\n\n<file path=\"docs/principles.md\">\n" + page + "</file>"
	}
	var last work.Attempt
	var main string
	for _, page := range []string{"one\n\ntwo\n", "later\n"} {
		main = commit(page)
		run, err := r.Start("T", order.Revision, func() (string, error) { return main, nil })
		if err == nil || run.NotStarted {
			t.Fatal(run, err)
		}
		none := ": no such file at the start of your worktree."
		ends(run.Evidence, "\n\nThese files are here in full, as they are at the start of your worktree:"+block(page)+
			"\n\ngone.md"+none+"\n\ndocs"+none+"\n\npicture"+none)
		last = run.Assignment.Attempt
		if page != "later\n" {
			must(s.End(p.Manager, work.Ended{Ticket: "T", Reason: "r"}, true))
		}
	}
	// What the first could not do, a second does with the role's own model.
	used, err := os.ReadFile(models)
	must(err)
	if want := "small\n" + r.Implementer().Model + "\n"; string(used) != want {
		t.Fatalf("models %q, want %q", used, want)
	}

	// Two merged tickets get a code review each, of a version with and one without the page.
	seen := map[string]bool{}
	review := func(a work.Attempt, main, want string) {
		t.Helper()
		must(s.Attach(work.Target{Attempt: a, Session: project.Session{Home: home, ID: "worker " + a.Ticket}, Root: home, Base: "base"}))
		worktest.Land(t, s, a, main)
		due, err := s.FirstStarts()
		must(err)
		for _, f := range due {
			if f.Kind != work.CodeReview {
				continue
			}
			if err = r.Job(f.Job); err == nil {
				t.Fatal("the stand-in reviewed")
			}
			folders, err := filepath.Glob(filepath.Join(dir, "execution-*", "checkout"))
			must(err)
			for _, folder := range folders {
				if folder = filepath.Dir(folder); !seen[folder] {
					seen[folder] = true
					data, err := os.ReadFile(filepath.Join(folder, "order.txt"))
					must(err)
					if !strings.HasSuffix(string(data), "}"+want) {
						t.Fatalf("%s, want at its end %q", data, want)
					}
					return
				}
			}
		}
		t.Fatal("no code review began")
	}
	review(last, main, block("later\n"))
	a, err := s.Take("U", plain("U"))
	must(err)
	review(a.Attempt, bare, "")
}
