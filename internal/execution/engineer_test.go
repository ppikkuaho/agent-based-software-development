package execution

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// A failed long test is told once, with exactly the merges that can be its
// cause. With a wrong list somebody searches in the wrong change, and nothing
// else would show that: the message is all that its reader gets.
func TestAFailedLongTestIsToldOnceWithItsMerges(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	repo := filepath.Join(root, "project")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=f", "-c", "user.email=f@example.invalid"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	must(os.Mkdir(repo, 0700))
	git("init", "-q", "-b", "main")
	merge := func(ticket string) string {
		git("commit", "-q", "--allow-empty", "-m", "Merge "+ticket)
		return git("rev-parse", "HEAD")
	}
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", repo)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: repo, Modules: filepath.Join(root, "modules")}}, s: s}
	told := func(version, outcome string) []string {
		t.Helper()
		must(s.RecordTrial(work.Trial{Test: "story", Version: version, Began: "b", Ended: "e", Outcome: outcome, Folder: "/out"}))
		var texts []string
		for range 2 { // The second look finds it told.
			must(w.tellFailures())
		}
		all, err := s.Pending(p.Manager)
		must(err)
		for _, m := range all {
			texts = append(texts, m.Text)
		}
		return texts
	}
	is := func(got []string, want ...string) {
		t.Helper()
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("told:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	short := func(version string) string { return git("rev-parse", "--short", version) }

	never := merge("never")
	first := "The long test story failed on " + never + ". It has not passed before. Its output: /out/story.log."
	is(told(never, work.Fail), first)
	pass := merge("pass")
	is(told(pass, work.Pass), first)
	merge("one")
	two := merge("two")
	between := "; these merges lie between: Merge one (" + git("rev-parse", "--short", "HEAD~1") + "), Merge two (" + short(two) + ")"
	second := "The long test story failed on " + two + ". It last passed on " + pass + between + ". Its output: /out/story.log."
	is(told(two, work.Fail), first, second)
	unsure := merge("unsure")
	is(told(unsure, work.Unknown), first, second)
	last := merge("last")
	third := "The long test story failed on " + last + ". It last passed on " + pass + between + ", Merge unsure (" + short(unsure) + "), Merge last (" + short(last) + "). Its output: /out/story.log."
	is(told(last, work.Fail), first, second, third)
}

// Slow merges are told when they become slow, and not at every merge after it.
// Nothing is stored for this, so only a run of merges shows a repeated or a
// missing message.
func TestSlowMergesAreToldOnceUntilTheyWereFastAgain(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	repo := filepath.Join(root, "project")
	must(os.Mkdir(repo, 0700))
	must(os.WriteFile(filepath.Join(repo, "pipeline.json"), []byte(`{"fast": {"x": {"run": "true"}}, "budget": 30}`), 0600))
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=f", "-c", "user.email=f@example.invalid", "commit", "-q", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		must(cmd.Run())
	}
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", repo)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: filepath.Join(repo, ".git"), Modules: filepath.Join(root, "modules")}}, s: s}
	merges := func(n int, took time.Duration, messages int) {
		t.Helper()
		for range n {
			time.Sleep(2 * time.Millisecond) // The records compare milliseconds.
			ended := time.Now()
			_, err := db.Exec(`INSERT INTO merges(who,revision,report,files,submitted,outcome,ended) VALUES('w','r','{}','',?,'merged',?)`, ended.Add(-took).Format(time.RFC3339Nano), ended.Format(time.RFC3339Nano))
			must(err)
		}
		for range 2 { // The second look finds it told.
			must(w.tellSlow())
		}
		told, err := s.Pending(p.Manager)
		must(err)
		if len(told) != messages {
			t.Fatalf("%d messages, want %d: %v", len(told), messages, told)
		}
		for _, m := range told {
			if m.Text != "The last ten merges took 40.0 seconds in the middle. The budget is 30 seconds." {
				t.Fatal(m.Text)
			}
		}
	}
	const fast, slow = 10 * time.Second, 40 * time.Second
	merges(9, slow, 0) // fewer than ten
	merges(1, slow, 1)
	merges(12, slow, 1) // still above
	merges(10, fast, 1) // below again
	merges(4, slow, 1)  // not yet the middle
	merges(6, slow, 2)
}
