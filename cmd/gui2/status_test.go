package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/work"
)

// contents is every file and folder below root.
func contents(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			fmt.Fprintln(h, path)
			return err
		}
		data, err := os.ReadFile(path)
		fmt.Fprintf(h, "%s %x\n", path, sha256.Sum256(data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// People look at a project while another build runs it, and believe what they
// read. So looking leaves everything as it is: the records of an older build,
// the queue, and a project that has no records yet. And a part that cannot be
// read says so, instead of looking like nothing.
func TestStatusOnlyReadsAndNamesWhatItCannotRead(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	p, err := project.Establish(manager, "", filepath.Join(home, "pace"))
	must(err)
	page := func(want, never string) {
		t.Helper()
		before := contents(t, home)
		v, err := settled(p)
		must(err)
		text := strings.Join(strings.Fields(v.page(time.Now())), " ")
		if !strings.Contains(text, want) || strings.Contains(text, never) {
			t.Fatalf("want %q and not %q in\n%s", want, never, text)
		}
		if contents(t, home) != before {
			t.Fatal("reading changed something")
		}
	}
	page("Production has not begun", "PROGRESS")

	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("a tool for runners")
	must(err)
	_, err = s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "x", AuthorizationRef: "y"})
	must(err)
	dir, err := p.ExistingOperations()
	must(err)
	authority, queue := filepath.Join(home, "authority.git"), filepath.Join(home, "queue")
	must(exec.Command("git", "init", "-q", "--bare", authority).Run())
	must(os.Mkdir(queue, 0700))
	settings, err := json.Marshal(map[string]string{"Authority": authority, "QueueState": queue})
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0600))
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	// What a build before this one left.
	_, err = db.Exec(`DROP TABLE assignment_changes; DROP VIEW withdrawn; CREATE VIEW withdrawn AS SELECT ticket FROM tickets; PRAGMA user_version=1`)
	must(err)
	page("Architect Starts when production continues", "could not be read")

	must(os.Remove(queue))
	page("The merge queue could not be read: "+queue+" is missing. Coordinator", "The checks could not be read")
	must(os.WriteFile(filepath.Join(dir, "work.sqlite"), []byte(strings.Repeat("not a database ", 100)), 0600))
	if v, err := settled(p); err == nil {
		t.Fatal("a page without records:", v.page(time.Now()))
	}
}

// A person sees that a check is under way and since when, also while the pool
// is slow. The page once asked for one check after the other and then dropped
// all of them, and it took the time of the request for that of the start,
// because the pool writes +0200. And questions that outlived their page once
// overloaded the pool. No other test has a check on the page.
func TestStatusShowsAChecksRealStart(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", home)
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "", filepath.Join(home, "pace"))
	must(err)
	dir, err := p.Operations()
	must(err)
	started := time.Now().Add(-3 * time.Hour).In(time.FixedZone("", 2*60*60))
	// The stand-in's client ends with the file "over" or with the test's folder.
	client := `#!/bin/sh
cd "$(dirname "$0")" || exit 2
case $1 in
status) echo $$ >> asked; while test -e slow && ! test -e over; do sleep 0.05; done; echo "$2 running";;
free|list|log|fetch|stop) echo $$ >> asked; exit 2;;
*)	echo "offload: dir-$(basename "$OLDPWD")-abcd-gui2-check-261224-010203-abcd on any Linux host: 1 CPUs"
	echo "offload: start ` + started.Format("2006-01-02T15:04:05-0700") + ` on srv1"
	touch sent
	while test -e sent && ! test -e over; do sleep 0.05; done; exit 130;;
esac
`
	bin, root := filepath.Join(home, "bin"), filepath.Join(home, "worktree")
	must(os.Mkdir(bin, 0700))
	must(os.Mkdir(root, 0700))
	put := func(path, text string) { t.Helper(); must(os.WriteFile(path, []byte(text), 0700)) }
	put(filepath.Join(bin, "offload"), client)
	put(filepath.Join(dir, "settings.json"), "{}")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	put(filepath.Join(root, "go.mod"), "module x\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t", "commit", "-qm", "x"}} {
		must(exec.Command("git", append([]string{"-C", root}, args...)...).Run())
	}
	base, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	must(err)
	put(filepath.Join(home, "go.tgz"), "")
	put(filepath.Join(home, "modules.tgz"), "")
	checks := development.GoCheck{SDK: filepath.Join(home, "go.tgz"), Modules: filepath.Join(home, "modules.tgz"), Runs: filepath.Join(dir, "runs")}
	w := development.Workspace{Root: root, Base: strings.TrimSpace(string(base))}
	begun, err := checks.Begin(w, development.What{}, 1)
	must(err)
	followed := make(chan error, 1)
	go func() { _, err := checks.Follow(root, begun.Run); followed <- err }()
	defer func() { put(filepath.Join(bin, "over"), ""); <-followed }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(bin, "sent")); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("never sent")
		}
	}

	now := time.Now()
	shown := func(want string) {
		t.Helper()
		v := &view{p: p, entered: true, unread: map[string]error{}}
		for _, name := range []string{"one", "two"} {
			a := work.Attempt{Ticket: name, Number: 1}
			v.tickets = append(v.tickets, work.TicketProgress{Attempt: a, Title: name, State: work.Assigned, Target: &work.Target{Attempt: a, Root: root}})
		}
		must(os.RemoveAll(filepath.Join(bin, "asked")))
		must(v.outside())
		asked, err := os.ReadFile(filepath.Join(bin, "asked"))
		must(err)
		pids := strings.Fields(string(asked))
		if len(pids) != len(v.tickets) {
			t.Fatalf("%d questions for %d checks", len(pids), len(v.tickets))
		}
		for _, text := range pids {
			if pid, err := strconv.Atoi(text); err != nil || syscall.Kill(pid, 0) == nil {
				t.Fatal("a question outlives its page", text, err)
			}
		}
		if text := strings.Join(strings.Fields(v.page(now)), " "); strings.Count(text, want) != 2 {
			t.Fatalf("not twice %q in\n%s", want, text)
		}
	}
	at := &writer{now: now}
	shown("Its check is running on srv1 " + at.moment("since", started) + ".")
	if r, err := checks.Result(begun.Run); err != nil || r.State != "running since "+started.Format(time.RFC3339)+" on srv1" {
		t.Fatal("dev result says something else:", r.State, err)
	}
	patience = time.Second
	t.Cleanup(func() { patience = 14 * time.Second })
	put(filepath.Join(bin, "slow"), "")
	shown("Its check was asked for " + at.moment("at", begun.Started) + " and started " + at.moment("at", started) + " on srv1. How far it is now cannot be seen: only the answer")
}
