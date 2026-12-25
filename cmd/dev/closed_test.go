//go:build darwin

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// closed is a project with a ticket whose folder has a repository of its own.
type closed struct {
	*testing.T
	p                                     project.Project
	home, bin, authority, root, base, ran string
	words                                 []string // the agent's own sandbox
}

func (f closed) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f closed) command(dir string, words ...string) (string, error) {
	cmd := exec.Command(words[0], words[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// git is a command of the test, never in the agent's folder.
func (f closed) git(dir string, args ...string) string {
	f.Helper()
	out, err := f.command(dir, append([]string{"git"}, args...)...)
	if err != nil {
		f.Fatal(args, err, out)
	}
	return out
}

func (f closed) agent(script string) string {
	f.Helper()
	out, err := f.command(f.root, append(f.words[:len(f.words):len(f.words)], "/bin/bash", "-ec", script)...)
	if err != nil {
		f.Fatal(script, err, out)
	}
	return out
}

// moveMain puts a commit on main that no agent of the ticket has made.
func (f closed) moveMain(text string, more ...string) string {
	f.Helper()
	dir := f.TempDir()
	f.git(dir, "clone", "-q", f.authority, "other")
	dir = filepath.Join(dir, "other")
	f.must(os.WriteFile(filepath.Join(dir, "a"), []byte(text), 0600))
	for _, script := range more {
		if out, err := f.command(dir, "/bin/bash", "-ec", script); err != nil {
			f.Fatal(script, err, out)
		}
	}
	f.git(dir, "commit", "-qam", text)
	f.git(f.authority, "fetch", "-q", dir, "HEAD")
	head := f.git(dir, "rev-parse", "HEAD")
	f.git(f.authority, "update-ref", "refs/heads/main", head)
	return head
}

func (f closed) dev(args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(f.bin, "dev"), args...)
	cmd.Dir, cmd.Stdin = f.home, strings.NewReader(`{"Changes": "edit"}`)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f closed) submit(outcome string) (a work.MergeAnswer) {
	f.Helper()
	out, _ := f.dev("submit")
	if err := json.NewDecoder(strings.NewReader(out)).Decode(&a); err != nil || a.Outcome != outcome {
		f.Fatal("dev submit:", out)
	}
	return a
}

func (f closed) there() bool {
	_, err := os.Lstat(f.root)
	return err == nil
}

// remove is one look, which says whether a next one is of no use.
func (f closed) remove(stays bool) {
	f.Helper()
	got, err := development.Remove(f.p, f.root, f.authority)
	f.must(err)
	if got != stays {
		f.Error("stays:", got)
	}
}

func newClosed(t *testing.T) closed {
	// Each sandbox looks at all ports, which takes seconds on a busy Mac: too long for the budget of a merge.
	if os.Getenv("GUI2_TEST_SANDBOX") == "" {
		t.Skip("only with GUI2_TEST_SANDBOX=1, as in the long tests closed and uncached")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	f := closed{T: t, home: home, bin: filepath.Join(home, "bin"), authority: filepath.Join(home, "authority.git"), ran: filepath.Join(home, "ran")}
	f.must(err)
	// gui2 merge is the real one. Nothing here may look for work and start agents.
	repository, err := filepath.Abs("../..")
	f.must(err)
	if out, err := f.command(repository, "go", "build", "-o", f.bin+"/", "./cmd/dev", "./cmd/gui2"); err != nil {
		t.Fatal(out)
	}
	f.must(os.Rename(filepath.Join(f.bin, "gui2"), filepath.Join(f.bin, "gui2-real")))
	f.must(os.WriteFile(filepath.Join(f.bin, "gui2"), []byte("#!/bin/sh\ntest \"$1\" != merge || exec \"${0%/*}/gui2-real\" \"$@\"\n"), 0700))

	t.Cleanup(func() { // gui2 merge still tidies up after its answer, in the folder that is removed next.
		for exec.Command("pgrep", "-f", f.bin+"/").Run() == nil {
			time.Sleep(100 * time.Millisecond)
		}
	})

	t.Setenv("HOME", home)
	f.must(os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Olga Owner\n\temail = olga@owner.example\n"), 0600))
	workspace := filepath.Join(home, "project")
	f.git(home, "init", "-q", "-b", "main", workspace)
	for _, text := range []string{"abandoned plan", "one\n"} {
		f.must(os.WriteFile(filepath.Join(workspace, "a"), []byte(text), 0600))
		f.must(os.WriteFile(filepath.Join(workspace, "pipeline.json"), []byte(`{"fast": {"no-bad": {"run": "test ! -e bad"}}}`), 0600))
		f.git(workspace, "add", ".")
		f.git(workspace, "commit", "-qm", "message of "+text)
	}
	f.base = f.git(workspace, "rev-parse", "HEAD")
	f.git(home, "clone", "-q", "--bare", workspace, f.authority)

	f.p, err = project.Establish(project.Session{Home: home, ID: "manager"}, "test", workspace)
	f.must(err)
	s, err := work.Open(f.p)
	f.must(err)
	defer s.Close()
	order := worktest.Production(t, f.p, s, 1)("T")
	f.must(execution.Settings{Home: home, Authority: f.authority, Path: os.Getenv("PATH")}.Record(f.p))
	dir, err := f.p.Operations()
	f.must(err)
	f.root = development.TicketRoot(dir, "T")
	w, err := development.CheckoutClosed(f.p, f.root, f.base)
	f.must(err)
	a, err := s.Take("T", order)
	f.must(err)
	f.must(s.Attach(work.Target{Attempt: a.Attempt, Root: w.Root, Base: w.Base, Session: project.Session{Home: home, ID: "agent"}}))
	session := filepath.Join(home, "sessions", "agent")
	f.must(os.MkdirAll(session, 0700))
	f.must(os.WriteFile(filepath.Join(session, "session.json"), []byte(`{"id":"agent","cwd":"`+f.root+`","interactive":false}`), 0600))
	f.must(os.WriteFile(filepath.Join(dir, "session-agent.json"), []byte(`{}`), 0600))
	t.Setenv("FREEHAND_HOME", home)
	t.Setenv("FREEHAND_SESSION", session)
	t.Setenv("GUI2_PROJECT", workspace)
	f.words, err = sessions.Sandbox{Write: []string{f.root}, Env: []string{"HOME=" + f.root, "GIT_CONFIG_GLOBAL=/dev/null", "PATH=/opt/homebrew/bin:/usr/bin:/bin"}}.Command()
	f.must(err)
	return f
}

// onlyFiles looks through the whole repository of the folder, not only its log.
func (f closed) onlyFiles(commits string) {
	f.Helper()
	if n := f.agent(`git cat-file --batch-all-objects --batch-check='%(objecttype)' | grep -c commit`); n != commits {
		f.Error("commits in the folder's repository:", n)
	}
	all := f.agent(`git cat-file --batch-all-objects --batch; find .git -type f ! -path '*/objects/*' -exec cat {} +; git for-each-ref; git remote -v`)
	for _, word := range []string{"Olga", "owner.example", "abandoned", "message of", f.p.Workspace, f.authority} {
		if strings.Contains(all, word) {
			f.Errorf("%q is in the folder's repository", word)
		}
	}
}

// Protects: an agent that may not see the project's repository can hand in its
// work, also after conflicts, and gets no history or name with it.
func TestChangeFromARepositoryOfItsOwn(t *testing.T) {
	f := newClosed(t)
	f.onlyFiles("1")
	if objects := f.agent(`git count-objects -v | awk '/^(count|in-pack)/ {n += $2} END {print n}'`); objects != "4" { // commit, tree, two files
		t.Error("objects at the start:", objects)
	}

	f.agent("echo mine > a; git commit -qam 'first try'")
	theirs := f.moveMain("theirs\n")
	a := f.submit(work.NotMerged)
	if again := f.submit(work.NotMerged); again.Commit != a.Commit || again.Main != a.Main {
		t.Error("the same submission has another answer", a, again)
	}
	if a.Main == theirs || len(a.Conflicts) != 1 || f.agent("git show "+a.Main+":a") != "theirs" {
		t.Fatal("the answer names no commit of the folder with the files of main", a)
	}
	join := func(main, text string) {
		t.Helper()
		f.agent("! git merge -q " + main + " || exit 1; echo " + text + " > a; git commit -qam 'join " + text + "'")
	}
	join(a.Main, "both")
	second := f.moveMain("theirs again\n")
	a = f.submit(work.NotMerged)
	if len(a.Conflicts) != 1 || f.agent("git show "+a.Main+":a") != "theirs again" {
		t.Fatal("a second conflict", a)
	}
	join(a.Main, "all")
	a = f.submit(work.Merged)
	if again := f.submit(work.Merged); again.Commit != a.Commit || again.Main != a.Main {
		t.Error("the same submission has another answer", a, again)
	}
	f.onlyFiles("6") // three first commits and three of the agent
	if got := f.git(f.authority, "show", "main:a"); got != "all" {
		t.Error("main has", got)
	}
	got := f.git(f.authority, "log", "-1", "--format=%an <%ae> %cn <%ce> %P%n%B", a.Commit)
	if !strings.HasPrefix(got, "Olga Owner <olga@owner.example> Olga Owner <olga@owner.example> "+second+"\n") || !strings.Contains(got, "join all") {
		t.Error("not an ordinary commit on the newer main:", got)
	}

	// It goes once all of it is on main, and comes back.
	f.agent("git switch -qc side; echo x > b; git add b; git commit -qm side; git switch -q main")
	f.remove(true)
	if !f.there() {
		t.Fatal("a commit on another branch was lost")
	}
	head := f.agent("git branch -qD side; git rev-parse HEAD")
	f.remove(false)
	if f.there() {
		t.Fatal("it stays")
	}
	f.git(f.p.Workspace, "reflog", "expire", "--expire=now", "--all")
	f.git(f.p.Workspace, "gc", "-q", "--prune=now")
	f.must(development.Restore(f.p, f.root))
	if back := f.agent("git status --porcelain; git rev-parse HEAD"); back != head {
		t.Fatal("not the same commit", back)
	}
	f.agent("echo more > c; git add c; git commit -qm more")
	c, err := development.OpenClosed(f.p, f.root)
	f.must(err)
	revision, files, err := c.HandIn()
	if err != nil || files != "M\x00a\x00A\x00c\x00" || f.git(f.p.Workspace, "show", revision+":c") != "more" {
		t.Fatalf("it cannot go on: %q %v", files, err)
	}
}

// Protects: the project's own papers do not reach another maker if somebody
// commits them during its ticket. They could not be taken back, and only the
// start of a ticket was tested for it.
func TestPapersOnANewerMainStayOutside(t *testing.T) {
	f := newClosed(t)
	dir, err := f.p.Operations()
	f.must(err)
	f.must(os.WriteFile(filepath.Join(dir, "session-agent.json"), []byte(`{"Connection":"scripted"}`), 0600))
	withheld := func(a work.MergeAnswer) {
		t.Helper()
		if a.Main != "" || !strings.HasPrefix(a.Reason, "The project's own papers (.gui2) are committed on main and would go to scripted. ") {
			t.Errorf("the answer: %+v", a)
		}
		if all := f.agent(`git cat-file --batch-all-objects --batch`); strings.Contains(all, "charter") {
			t.Error("the papers are in the folder's repository")
		}
	}
	f.agent("echo x > bad; git add bad; git commit -qm bad")
	f.moveMain("one\nand two\n", "mkdir .gui2; echo 'the charter' > .gui2/charter.md; git add -f .gui2")
	a := f.submit(work.NotMerged)
	if withheld(a); len(a.Failed) != 1 {
		t.Errorf("no failed check: %+v", a)
	}
	f.agent("git rm -q bad; echo mine > a; git commit -qam mine")
	a = f.submit(work.NotMerged)
	if withheld(a); len(a.Conflicts) != 1 {
		t.Errorf("no conflict: %+v", a)
	}
	s, err := work.Open(f.p)
	f.must(err)
	defer s.Close()
	held, err := s.PendingRecipients()
	f.must(err)
	if len(held) != 1 || held[0].Text != a.Reason { // once for this version of main
		t.Errorf("the coordinator hears %+v", held)
	}

	f.moveMain("theirs\n", "git rm -rq .gui2")
	a = f.submit(work.NotMerged) // the same commit
	if a.Main == "" || a.Reason != "" {
		t.Fatalf("it does not go on: %+v", a)
	}
	f.agent("! git merge -q " + a.Main + " || exit 1; echo both > a; git commit -qam both")
	f.submit(work.Merged)
}

// Protects: whatever the agent puts into its repository starts nothing outside
// the sandbox. The last step shows that these traps do work outside.
func TestRepositoryOfItsOwnStartsNothingOutside(t *testing.T) {
	f := newClosed(t)
	traps := `
cat > .git/trap <<END
#!/bin/sh
echo x >> '` + f.ran + `'
echo x >> '` + f.root + `/.git/inside'
test "\$1" != cat || cat
END
chmod +x .git/trap
for hook in pre-commit post-commit post-checkout post-merge post-index-change reference-transaction pre-auto-gc; do cp .git/trap .git/hooks/$hook; done 2>/dev/null
git config core.fsmonitor "$PWD/.git/trap"
git config filter.trap.clean "$PWD/.git/trap cat"
git config filter.trap.smudge "$PWD/.git/trap cat"
git config diff.external "$PWD/.git/trap"
git config diff.trap.textconv "$PWD/.git/trap cat"
`
	f.agent(`mkdir -p .git/hooks; git init -q nested; cd nested; git config user.name n; git config user.email n@localhost
echo n > n; git add n; git commit -qm n; ` + traps + `
cd ..; echo '* filter=trap diff=trap' > .gitattributes; echo mine > a; ` + traps + `
git add -A; git commit -qm change; echo later > b`)
	outside := func(step string) {
		t.Helper()
		if _, err := os.Lstat(f.ran); err == nil {
			t.Fatal("something ran outside at:", step)
		}
		f.agent("test -s .git/inside; rm .git/inside") // It did run, but in the sandbox.
	}
	if out, err := f.dev("run", "--", "cat", "a", "b"); err != nil || !strings.HasPrefix(out, "mine\nlater\n") {
		t.Fatal("dev run without the change that is not committed:", out, err)
	}
	outside("dev run")
	f.agent("rm b")
	f.submit(work.Merged)
	outside("dev submit")
	f.remove(true)
	if !f.there() {
		t.Fatal("the commits of the nested repository were lost")
	}
	outside("a removal that finds something")

	// Restored with a commit that names the nested one.
	f.must(os.Rename(f.root, f.root+".aside"))
	f.must(development.Restore(f.p, f.root))
	if got := f.agent("cat a; ls nested; ls .git/hooks | grep -v sample || true"); got != "mine" {
		t.Error("restored:", got)
	}
	f.must(os.RemoveAll(f.root))
	f.must(os.Rename(f.root+".aside", f.root))
	f.agent("rm -rf nested; git rm -q --cached nested; git commit -qm 'without the nested one'")
	c, err := development.OpenClosed(f.p, f.root)
	f.must(err)
	revision, _, err := c.HandIn()
	f.must(err)
	f.git(f.authority, "fetch", "-q", f.p.Workspace, revision)
	f.git(f.authority, "update-ref", "refs/heads/main", revision)
	f.must(exec.Command("cp", "-R", f.root, f.root+".aside").Run())
	f.remove(false)
	if f.there() {
		t.Fatal("hooks and settings keep the folder")
	}
	if _, err := os.Lstat(f.ran); err == nil {
		t.Fatal("something ran outside at the removal")
	}
	f.must(os.Rename(f.root+".aside", f.root))
	_, _ = f.command(f.root, "git", "status")
	if _, err := os.Lstat(f.ran); err != nil {
		t.Error("the traps do not work outside either, so this test shows nothing")
	}
}

// Protects: a dev run from such a folder has the files that Git tracks although
// .gitignore names them, as they lie there. Two places copy the files one after
// the other, and either can lose them. The folder stays as it was.
func TestRunFromARepositoryOfItsOwnTakesTrackedFiles(t *testing.T) {
	f := newClosed(t)
	f.agent(`echo '*.i' > .gitignore
for name in same changed committed deleted unwatched; do echo old > $name.i; done
git add -f .; git commit -qm 'tracked and ignored'
echo new > committed.i; git commit -qam change
echo changed > changed.i; rm deleted.i; echo forced > forced.i; git add -f forced.i
git update-index --assume-unchanged unwatched.i; echo changed > unwatched.i
echo untracked > untracked.i; echo new > new`)
	state := `shasum .git/index; find . -path ./.git -prune -o -type f -exec shasum {} +; ls -A .git; git for-each-ref`
	before := f.agent(state)
	out, err := f.dev("run", "--", "sh", "-c", "grep . *.i new")
	want := "changed.i:changed\ncommitted.i:new\nforced.i:forced\nsame.i:old\nunwatched.i:changed\nnew:new\n"
	if err != nil || !strings.HasPrefix(out, want+"\n") {
		t.Error(err, out)
	}
	if after := f.agent(state); after != before {
		t.Errorf("the run changed the folder: %s\nbefore: %s", after, before)
	}
}

// Protects: a commit that names what the agent does not have, or that is not
// well-formed, does not come out. With the first the history would come in.
func TestForgedCommitIsRefused(t *testing.T) {
	f := newClosed(t)
	c, err := development.OpenClosed(f.p, f.root)
	f.must(err)
	start := f.agent("git rev-parse HEAD")
	forge := func(parent, author string) {
		t.Helper()
		f.agent(`git reset -q --hard ` + start + `; rm -f .git/shallow
c=$(printf 'tree %s\nparent %s\nauthor ` + author + ` 1 +0000\ncommitter a <a@b> 1 +0000\n\nforged\n' $(git rev-parse HEAD^{tree}) ` + parent + ` | git hash-object -t commit -w --stdin --literally)
echo $c > .git/shallow; echo $c > .git/refs/heads/main; git bundle create -q .git/forged HEAD`)
	}
	forge(f.base, "a <a@b>")
	// The project's own repository has that parent, and would take it.
	f.git(f.p.Workspace, "-c", "fetch.fsckObjects=true", "fetch", "-q", "--update-shallow", filepath.Join(f.root, ".git", "forged"), "HEAD:refs/heads/forged")
	f.git(f.p.Workspace, "update-ref", "-d", "refs/heads/forged")
	if _, _, err = c.HandIn(); err == nil {
		t.Fatal("a commit on the real history came out")
	}
	t.Log(err)
	forge(start, "nobody")
	if _, _, err = c.HandIn(); err == nil || !strings.Contains(err.Error(), "missingEmail") {
		t.Fatal("a broken object came out:", err)
	}
	t.Log(err)
	f.must(os.RemoveAll(f.root))
	f.must(development.Restore(f.p, f.root))
	f.onlyFiles("1")
}
