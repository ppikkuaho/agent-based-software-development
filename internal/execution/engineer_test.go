package execution

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// Nobody else tells these: a failed long test, a round that cannot run, slow
// merges, a version in use or turned back, a missing nightly copy. Each must come
// once, not at every look, with what its reader needs to search in the right place.
func TestEachMessageComesOnce(t *testing.T) {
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
	git("init", "-q", "-b", "main")
	must(os.WriteFile(filepath.Join(repo, "pipeline.json"), []byte(`{"fast": {"x": {"run": "true"}}, "budget": 30, "build": "true", "long": {"story": {"run": "true", "every": "merge"}}}`), 0600))
	git("add", ".")
	merge := func(ticket string) string {
		t.Helper()
		git("commit", "-q", "--allow-empty", "-m", "Merge "+ticket)
		return git("rev-parse", "HEAD")
	}
	first := merge("first")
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
	w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: repo, Modules: filepath.Join(root, "modules")}}, s: s}
	// told looks twice, and wants so many messages with this beginning. It returns the last.
	told := func(beginning string, count int, says ...string) string {
		t.Helper()
		for range 2 {
			must(w.tellDue())
		}
		all, err := s.Pending(p.Manager)
		must(err)
		var texts []string
		for _, m := range all {
			if strings.HasPrefix(m.Text, beginning) {
				texts = append(texts, m.Text)
			}
		}
		if len(texts) != count {
			t.Fatalf("%d messages, want %d: %q", len(texts), count, texts)
		}
		if count == 0 {
			return ""
		}
		for _, part := range says {
			if !strings.Contains(texts[count-1], part) {
				t.Fatalf("%q does not say %q", texts[count-1], part)
			}
		}
		return texts[count-1]
	}
	trial := func(test, version, outcome string) {
		t.Helper()
		must(s.RecordTrial(work.Trial{Test: test, Version: version, Began: "b", Ended: time.Now().Format(time.RFC3339Nano), Outcome: outcome, Folder: "/out"}))
	}

	// Versions in use at most once a day, without one that was turned back.
	self, err := os.Executable()
	must(err)
	self, err = filepath.EvalSymlinks(self)
	must(err)
	app := filepath.Dir(filepath.Dir(self))
	const a, b, c = "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc"
	for _, name := range []string{a, "current", "bad-" + b, "bad-" + c} {
		t.Cleanup(func() { os.Remove(filepath.Join(app, name)) })
	}
	must(os.Mkdir(filepath.Join(app, a), 0700))
	must(os.Symlink(a, filepath.Join(app, "current")))
	dayPasses := func() { // Everything recorded gets a day older.
		t.Helper()
		_, err := db.Exec(`UPDATE messages SET sent=strftime('%Y-%m-%dT%H:%M:%fZ',sent,'-1 day');
 UPDATE trials SET ended=strftime('%Y-%m-%dT%H:%M:%fZ',ended,'-1 day')`)
		must(err)
	}
	version := func(short string) string { return short + strings.Repeat("0", 28) }
	trial("use", version(a), work.Pass)
	dayPasses()
	told("Since ", 1, a)
	trial("use", version(b), work.Pass)
	told("Since ", 1) // the same day
	trial("use", version(c), work.Unknown)
	must(os.WriteFile(filepath.Join(app, "bad-"+c), nil, 0600)) // never came into use from here
	told("Version ", 0)
	must(os.WriteFile(filepath.Join(app, "bad-"+b), nil, 0600))
	told("Version ", 1, b, filepath.Base(filepath.Dir(self)))
	dayPasses()
	told("Since ", 1)

	// Slow merges again only after they were fast.
	merges := func(n int, took time.Duration) {
		t.Helper()
		for range n {
			time.Sleep(2 * time.Millisecond) // The records compare milliseconds.
			ended := time.Now()
			_, err := db.Exec(`INSERT INTO merges(who,revision,report,files,submitted,outcome,result,ended) VALUES('w','r','{}','',?,'merged','{}',?)`, ended.Add(-took).Format(time.RFC3339Nano), ended.Format(time.RFC3339Nano))
			must(err)
		}
	}
	const slow = "The last ten merges "
	merges(9, 40*time.Second)
	told(slow, 0)
	merges(1, 40*time.Second)
	told(slow, 1, "40 seconds")
	merges(12, 40*time.Second)
	told(slow, 1)
	merges(10, 10*time.Second)
	told(slow, 1)
	merges(10, 40*time.Second)
	told(slow, 2)

	// The nightly copy once for each good copy that became too old, and not before
	// a Mac that just woke could make one. The lines are those that copy.sh writes.
	copied := func(lines string) {
		t.Helper()
		must(os.WriteFile(filepath.Join(root, ".local/share/gui2/copy.txt"), []byte(lines), 0600))
	}
	ago := func(days int) string { return time.Now().AddDate(0, 0, -days).Format(time.DateOnly) }
	bin := filepath.Join(root, "bin")
	must(os.Mkdir(bin, 0700))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	sysctl := func(script string) {
		t.Helper()
		must(os.WriteFile(filepath.Join(bin, "sysctl"), []byte("#!/bin/sh\n"+script+"\n"), 0700))
	}
	woke := func(ago time.Duration) {
		t.Helper()
		sysctl(fmt.Sprintf(`test "$*" = "-n kern.boottime kern.waketime" || exit 1
echo "{ sec = %d, usec = 241228 } then"
echo "{ sec = %d, usec = 241228 } then"`, time.Now().Add(-50*time.Hour).Unix(), time.Now().Add(-ago).Unix()))
	}
	const missing = "No second copy "
	failed := "failed " + ago(0) + " 03:10: "
	woke(2 * time.Hour)
	told(missing, 0) // not installed
	copied("last good copy: " + ago(3) + "\n" + failed + "no answer\n")
	told(missing, 0)
	copied("last good copy: none since " + ago(12) + "\n" + failed + "no answer\n")
	told(missing, 1, ago(12), "no answer")
	copied("last good copy: " + ago(9) + "\n" + failed + "no answer\n")
	told(missing, 2, ago(9), "no answer")
	copied("last good copy: " + ago(9) + "\n" + failed + "no space\n") // the same copy, another failure
	told(missing, 2)
	copied("last good copy: " + ago(4) + ", without /x/project/.gui2\n") // no attempt after it
	woke(10 * time.Minute)
	told(missing, 2)
	woke(2 * time.Hour)
	told(missing, 3, ago(4))
	copied("last good copy: " + ago(5) + "\n")
	sysctl("exit 1")
	told(missing, 4, ago(5))

	// A failed long test with exactly the merges that can be its cause.
	const long = "The long test "
	trial("story", first, work.Fail)
	told(long, 1, first, "/out/story.log")
	pass := merge("pass")
	trial("story", pass, work.Pass)
	told(long, 1)
	merge("one")
	unsure := merge("two")
	trial("story", unsure, work.Unknown)
	told(long, 1)
	last := merge("three")
	trial("story", last, work.Fail)
	text := told(long, 2, last, pass, "Merge one (", "Merge two (", "Merge three (")
	if strings.Contains(text, "Merge pass") || strings.Contains(text, "Merge first") {
		t.Fatal(text)
	}

	// A round that cannot run leaves no result, so without a message it looks like success.
	next := merge("next")
	m, err := w.Merger(p)
	must(err)
	m.LongFails = LongFails(p, s)
	must(os.WriteFile(filepath.Join(dir, "long"), nil, 0600)) // in the way of its folder
	for range 2 {
		if m.Long(s) == nil {
			t.Fatal("the round ran")
		}
	}
	told("The round ", 1, next)
}

// A project without long tests must not pay for a test engineer, and one with
// them gets one, not one for each result. Its work never ends, so a reminder
// would wake it for ever. News about main must reach somebody before it is
// there too. No other test has a long test's result.
func TestTestEngineerStartsOnceAndOwesNothing(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("assignment")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	start := func(job string) project.Session {
		t.Helper()
		r, err := s.ReserveInitial(job, t.TempDir())
		must(err)
		session := project.Session{Home: root, ID: "session of " + job}
		must(s.AttachInitial(r, session))
		return session
	}
	due := func(want bool) {
		t.Helper()
		starts, err := s.FirstStarts()
		must(err)
		if slices.ContainsFunc(starts, func(f work.FirstStart) bool { return f.Job == "test-engineer" }) != want {
			t.Fatal("due", starts, "want", want)
		}
	}
	// A message gives its recipient a turn, which does nothing here.
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	hears := func(commit string, to project.Session) {
		t.Helper()
		must(MainFails(p, s)(commit, "go", "file"))
		if held, err := s.Pending(to); err != nil || len(held) != 1 || held[0].Text != mainFails(commit, "go", "file") {
			t.Fatal(to.ID, "was told", held, err)
		}
	}
	ended := func(version string) {
		t.Helper()
		must(s.RecordTrial(work.Trial{Test: "story", Version: version, Began: "b", Ended: "e", Outcome: work.Unknown, Folder: "f"}))
	}

	coordinator := start(entry.CoordinatorJob)
	due(false)
	ended("one")
	due(true)
	hears("one", coordinator)
	engineer := start("test-engineer")
	ended("two")
	due(false)
	hears("two", engineer)
	owed, err := s.Owed()
	must(err)
	if slices.ContainsFunc(owed, func(o work.Owed) bool { return o.Job == "test-engineer" }) {
		t.Fatal("it would be reminded", owed)
	}
}
