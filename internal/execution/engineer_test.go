package execution

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// A failed long test is told once, with exactly the merges that can be its
// cause. With a wrong list somebody searches in the wrong change, and nothing
// else would show that: the message is all that its reader gets. A round that
// cannot run leaves no result, so without a message it looks like success.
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
			must(w.tellDue())
		}
		all, err := s.Pending(p.Manager)
		must(err)
		for _, m := range all {
			if strings.HasPrefix(m.Text, "The long test ") {
				texts = append(texts, m.Text)
			}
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

	must(os.WriteFile(filepath.Join(repo, "pipeline.json"), []byte(`{"fast": {"x": {"run": "true"}}, "build": "sh inputs.sh && mkdir $GUI2_BUILD", "use": "sh inputs.sh",
 "long": {"story": {"run": "sh inputs.sh", "every": "merge", "use": true}}}`), 0600))
	must(os.WriteFile(filepath.Join(repo, "inputs.sh"), []byte(`grep -q a "$GUI2_INPUTS/input"`), 0600))
	git("add", ".")
	m, err := w.Merger(p)
	must(err)
	m.LongFails = LongFails(p, s)
	records, err := p.Operations()
	must(err)
	place := filepath.Join(records, "long")
	var want []string
	stopped := func(version, obstacle string) {
		t.Helper()
		must(os.WriteFile(obstacle, nil, 0600))
		want = append(want, notStarted("The round of long tests on "+version, &os.PathError{Op: "mkdir", Path: obstacle, Err: syscall.ENOTDIR}))
		for range 2 {
			if m.Long(s) == nil {
				t.Fatal("the round ran")
			}
		}
		all, err := s.Pending(p.Manager)
		must(err)
		var got []string
		for _, m := range all {
			if strings.HasPrefix(m.Text, "The round ") {
				got = append(got, m.Text)
			}
		}
		is(got, want...)
	}
	stopped(merge("long"), place)
	next := merge("next")
	stopped(next, place)
	must(os.Remove(place))
	must(os.Mkdir(place, 0700))
	stopped(next, filepath.Join(place, next)) // another reason

	// Build, long test and use find the folder of inputs.
	must(os.Remove(filepath.Join(place, next)))
	m.Inputs, m.Path = t.TempDir(), os.Getenv("PATH")
	must(os.WriteFile(filepath.Join(m.Inputs, "input"), []byte("a"), 0600))
	must(m.Long(s))
	for _, test := range []string{"build", "story", "use"} {
		if made, err := s.LastTrial(test); err != nil || made == nil || made.Version != next || made.Outcome != work.Pass {
			t.Fatal(test, made, err)
		}
	}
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

// Slow merges are told when they become slow, and not at every merge after it.
// Nothing is stored for this, so only a run of merges shows a repeated or a
// missing message. The message tells a slow merge from a long line, from the
// same ten merges, and says nothing of it if one of them has no beginning.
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
	const first = "The last ten merges took 40 seconds in the middle. The budget is 30 seconds."
	texts := []string{first, first + " The merge itself took 12 seconds in the middle; before that the changes waited in line."}
	merges := func(n int, took, itself time.Duration, messages int) { // Without itself the beginning is not known.
		t.Helper()
		for range n {
			time.Sleep(2 * time.Millisecond) // The records compare milliseconds.
			ended := time.Now()
			answer := work.MergeAnswer{Outcome: work.Merged}
			if itself != 0 {
				answer.Began = ended.Add(-itself)
			}
			result, err := json.Marshal(answer)
			must(err)
			_, err = db.Exec(`INSERT INTO merges(who,revision,report,files,submitted,outcome,result,ended) VALUES('w','r','{}','',?,'merged',?,?)`, ended.Add(-took).Format(time.RFC3339Nano), string(result), ended.Format(time.RFC3339Nano))
			must(err)
		}
		for range 2 { // The second look finds it told.
			must(w.tellDue())
		}
		told, err := s.Pending(p.Manager)
		must(err)
		told = slices.DeleteFunc(told, func(m work.Message) bool { return !strings.HasPrefix(m.Text, "The last ten merges ") })
		if len(told) != messages {
			t.Fatalf("%d messages, want %d: %v", len(told), messages, told)
		}
		for i, m := range told {
			if m.Text != texts[i] {
				t.Fatal(m.Text)
			}
		}
	}
	const fast, slow = 10 * time.Second, 40 * time.Second
	const short, long = 2 * time.Second, 12 * time.Second
	merges(9, slow, long, 0) // fewer than ten
	merges(1, slow, 0, 1)    // the only one without a beginning
	merges(12, slow, 0, 1)   // still above
	merges(6, fast, 0, 1)
	merges(4, fast, short, 1) // below again
	merges(4, slow, long, 1)  // not yet the middle
	merges(2, slow, long, 2)  // ten with a beginning, after others without
}

// keeper.sh turns a version back without a word to anybody, so this message is
// all that says it. It must come once, also when a test engineer takes over,
// and only in the project that put the version into use: all share the folder.
func TestAVersionTurnedBackIsToldOnceWhereItWasPutIntoUse(t *testing.T) {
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
	must(exec.Command("git", "init", "-q", "-b", "main", repo).Run())
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", repo)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: repo, Modules: filepath.Join(root, "modules")}}, s: s}
	self, err := os.Executable()
	must(err)
	self, err = filepath.EvalSymlinks(self)
	must(err)
	own := filepath.Dir(self)
	bad := func(commit string) string {
		t.Helper()
		file := filepath.Join(filepath.Dir(own), "bad-"+commit)
		t.Cleanup(func() { os.Remove(file) })
		must(os.WriteFile(file, []byte("why\n"), 0600))
		return file
	}
	used := func(short, outcome string) string {
		t.Helper()
		version := short + strings.Repeat("0", 28)
		must(s.RecordTrial(work.Trial{Test: "use", Version: version, Began: "b", Ended: time.Now().Format(time.RFC3339Nano), Outcome: outcome, Folder: "/out"}))
		return version
	}
	told := func(to project.Session, want ...string) {
		t.Helper()
		for range 2 { // The second look finds it told.
			must(w.tellDue())
		}
		all, err := s.Pending(to)
		must(err)
		var texts []string
		for _, m := range all {
			if strings.HasPrefix(m.Text, "Version ") {
				texts = append(texts, m.Text)
			}
		}
		if !slices.Equal(texts, want) {
			t.Fatalf("%s was told %q, want %q", to.ID, texts, want)
		}
	}

	file := bad("aaaaaaaaaaaa")
	told(p.Manager)
	used("bbbbbbbbbbbb", work.Pass) // in use and sound
	bad("cccccccccccc")
	used("cccccccccccc", work.Unknown) // never came into use from here
	told(p.Manager)
	version := used("aaaaaaaaaaaa", work.Pass)
	text := "Version " + version + " could not start an agent and was turned back to " + filepath.Base(own) + ". What it said: " + file + "."
	told(p.Manager, text)

	r, err := s.ReserveInitial("test-engineer", t.TempDir())
	must(err)
	engineer := project.Session{Home: root, ID: "engineer"}
	must(s.AttachInitial(r, engineer))
	told(engineer)
	told(p.Manager, text)
}

// Versions come into use by themselves, so this message is all that tells the
// user of them. It must come at most once a day, without a version that was
// turned back, and only in the project that put them into use.
func TestVersionsInUseAreToldOnceADayWhereTheyWerePutIntoUse(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	type place struct {
		w  *watcher
		db *sql.DB
	}
	open := func(name string) place {
		repo := filepath.Join(root, name)
		must(os.Mkdir(repo, 0700))
		must(exec.Command("git", "init", "-q", "-b", "main", repo).Run())
		p, err := project.Establish(project.Session{Home: root, ID: "manager of " + name}, name, repo)
		must(err)
		s, err := work.Open(p)
		must(err)
		t.Cleanup(func() { s.Close() })
		worktest.Production(t, p, s, 1)
		dir, err := p.Operations()
		must(err)
		db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
		must(err)
		t.Cleanup(func() { db.Close() })
		return place{&watcher{Runner: Runner{Project: p, Settings: Settings{Authority: repo, Modules: filepath.Join(root, "modules")}}, s: s}, db}
	}
	one, other := open("one"), open("other")
	self, err := os.Executable()
	must(err)
	self, err = filepath.EvalSymlinks(self)
	must(err)
	app := filepath.Dir(filepath.Dir(self))
	put := func(name string) {
		t.Helper()
		t.Cleanup(func() { os.Remove(filepath.Join(app, name)) })
		must(os.WriteFile(filepath.Join(app, name), []byte("why\n"), 0600))
	}
	used := func(letter string) {
		t.Helper()
		must(one.w.s.RecordTrial(work.Trial{Test: "use", Version: strings.Repeat(letter, 40), Began: "b", Ended: time.Now().Format(time.RFC3339Nano), Outcome: work.Pass, Folder: "/out"}))
	}
	dayPasses := func() { // Everything recorded gets a day older.
		t.Helper()
		_, err := one.db.Exec(`UPDATE messages SET sent=strftime('%Y-%m-%dT%H:%M:%fZ',sent,'-1 day');
 UPDATE trials SET ended=strftime('%Y-%m-%dT%H:%M:%fZ',ended,'-1 day')`)
		must(err)
	}
	told := func(in place, want ...string) {
		t.Helper()
		for range 2 { // The second look finds it told.
			must(in.w.tellDue())
		}
		all, err := in.w.s.Pending(in.w.Project.Manager)
		must(err)
		var texts []string
		for _, m := range all {
			if strings.HasPrefix(m.Text, "Since ") {
				texts = append(texts, m.Text)
			}
		}
		if !slices.Equal(texts, want) {
			t.Fatalf("told %q, want %q", texts, want)
		}
	}
	text := func(day, list, now string) string {
		return "Since " + day + " these versions came into use: " + list + ". The one in use now is " + now + ". Tell the user."
	}
	utc := func(days int) string { return time.Now().UTC().AddDate(0, 0, -days).Format(time.DateOnly) }
	const a, b, c, d, e = "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd", "eeeeeeeeeeee"

	must(os.Mkdir(filepath.Join(app, a), 0700))
	t.Cleanup(func() { os.Remove(filepath.Join(app, a)) })
	must(os.Symlink(a, filepath.Join(app, "current")))
	t.Cleanup(func() { os.Remove(filepath.Join(app, "current")) })
	told(one)
	used("b")
	used("a")
	used("b") // once in the list
	dayPasses()
	put("trying") // may still be turned back
	told(one)
	must(os.Remove(filepath.Join(app, "trying")))
	first := text(utc(1), b+", "+a, a)
	told(one, first)
	used("c")
	told(one, first) // the same day
	dayPasses()
	used("d")
	put("bad-" + d)
	second := text(utc(1), c, a) // turned back over two versions
	told(one, first, second)
	dayPasses()
	told(one, first, second) // none came into use
	used("e")
	put("bad-" + e)
	told(one, first, second) // only one that was turned back
	told(other)
}

// The nightly copy fails or stops without a word to anybody, so this message is
// all that says it before the copy is needed. It must come once for each good copy
// that became too old, and not before a Mac that just woke could make one. The lines are those that copy.sh writes.
func TestAMissingNightlyCopyIsToldOnceForEachGoodCopy(t *testing.T) {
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
	must(exec.Command("git", "init", "-q", "-b", "main", repo).Run())
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", repo)
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: repo, Modules: filepath.Join(root, "modules")}}, s: s}
	told := func(want ...string) {
		t.Helper()
		for range 2 { // The second look finds it told.
			must(w.tellDue())
		}
		all, err := s.Pending(p.Manager)
		must(err)
		var texts []string
		for _, m := range all {
			if strings.HasPrefix(m.Text, "No second copy ") {
				texts = append(texts, m.Text)
			}
		}
		if !slices.Equal(texts, want) {
			t.Fatalf("told %q, want %q", texts, want)
		}
	}
	copied := func(lines string) {
		t.Helper()
		must(os.WriteFile(filepath.Join(root, ".local/share/gui2/copy.txt"), []byte(lines), 0600))
	}
	ago := func(days int) string { return time.Now().AddDate(0, 0, -days).Format(time.DateOnly) }
	text := func(day, line string) string {
		return "No second copy of the code and the records has been made since " + day + ". It should be made every night on srv1. The last attempt said: " + line + ". Tell the user."
	}
	bin := filepath.Join(root, "bin")
	must(os.Mkdir(bin, 0700))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	sysctl := func(script string) {
		t.Helper()
		must(os.WriteFile(filepath.Join(bin, "sysctl"), []byte("#!/bin/sh\n"+script+"\n"), 0700))
	}
	awake := func(start, waking time.Duration) { // How long ago; 0 is no waking, as macOS writes it.
		t.Helper()
		line := func(ago time.Duration) string {
			at := time.Unix(0, 0)
			if ago != 0 {
				at = time.Now().Add(-ago)
			}
			return fmt.Sprintf("{ sec = %d, usec = 241228 } %s", at.Unix(), at.Format(time.ANSIC))
		}
		sysctl(`test "$*" = "-n kern.boottime kern.waketime" || exit 1
echo "` + line(start) + "\n" + line(waking) + `"`)
	}
	awake(2*time.Hour, 0)
	const away, full = "ssh: connect to host srv1 port 22: Operation timed out", "less than 11 GB are free on srv1"
	failed := "failed " + ago(0) + " 03:10: "

	told()                                                  // not installed
	copied("last good copy: none\n" + failed + away + "\n") // by an older copy.sh
	told()
	copied("last good copy: none since " + ago(3) + "\n" + failed + away + "\n")
	told()
	never := text(ago(12), away)
	copied("last good copy: none since " + ago(12) + "\n" + failed + away + "\n")
	told(never)
	copied("last good copy: " + ago(3) + "\n" + failed + away + "\n")
	told(never)
	first := text(ago(9), away)
	copied("last good copy: " + ago(9) + "\n" + failed + away + "\n")
	told(never, first)
	copied("last good copy: " + ago(9) + "\n" + failed + full + "\n") // the same copy, another failure
	told(never, first)
	partly := "last good copy: " + ago(4) + ", without /x/project/.gui2\n"
	silent := func(days int) string {
		return "No second copy of the code and the records has been made since " + ago(days) + ". It should be made every night on srv1. Tell the user."
	}
	copied(partly) // no attempt after it
	awake(10*time.Minute, 0)
	told(never, first)
	awake(50*time.Hour, 10*time.Minute)
	told(never, first)
	copied(partly + failed + full + "\n") // a failure waits as well
	told(never, first)
	copied(partly)
	awake(50*time.Hour, 2*time.Hour)
	told(never, first, silent(4))
	copied(partly + failed + full + "\n") // the same copy, now with a failure
	told(never, first, silent(4))
	copied("last good copy: " + ago(5) + "\n")
	sysctl("exit 1")
	told(never, first, silent(4), silent(5))
}
