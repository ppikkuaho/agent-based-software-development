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

// quick takes away the pause between two looks. Nothing changes a project here
// while a page is made, so a second look sees the same.
func quick(t *testing.T) {
	was := pause
	pause = 0
	t.Cleanup(func() { pause = was })
}

// People look at a project while another build runs it, and believe what they
// read. So looking leaves everything as it is: the records of an older build,
// the queue, and a project that has no records yet. And a part that cannot be
// read says so, instead of looking like nothing.
func TestStatusOnlyReadsAndNamesWhatItCannotRead(t *testing.T) {
	quick(t)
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
	must(os.Remove(filepath.Join(dir, "work.sqlite")))
	if v, err := settled(p); err == nil {
		t.Fatal("lost records look like a project before production:", v.page(time.Now()))
	}
}

// People act on the first line. It must not call for them, or for an agent that
// was never told, while gui2 continue is what is needed, nor call finished work
// unfinished. What is under way is read from locks and from another tool's
// files; if either changes, a wrong answer looks like an ordinary one.
func TestFirstLineIsRightWhileWorkingAfterACrashAndAtTheEnd(t *testing.T) {
	quick(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	t.Setenv("HOME", home)
	agent := func(id string) project.Session { return project.Session{Home: home, ID: id} }
	manager := agent("manager")
	p, err := project.Establish(manager, "", filepath.Join(home, "pace"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	page := func(want ...string) {
		t.Helper()
		v, err := settled(p)
		must(err)
		text := strings.Join(strings.Fields(v.page(time.Now())), " ")
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Fatalf("want %q in\n%s", w, text)
			}
		}
	}
	const stopped, decide, finished = "Production has stopped with unfinished work, and nothing is continuing it. To continue: gui2 continue", "Production goes on once somebody has decided", "Everything planned is finished: 1 of 1 stages are closed."

	brief, err := p.Retain("a tool for runners")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "x", AuthorizationRef: "y"})
	must(err)
	for id, job := range map[string]string{"architect": entry.ArchitectureJob, "coordinator": entry.CoordinatorJob} {
		r, err := s.ReserveInitial(entry, job, t.TempDir())
		must(err)
		must(s.AttachInitial(r, agent(id)))
	}
	draft := work.ArchitectureDraft{Job: entry.ArchitectureJob, Architecture: "a", Trace: "t", Rationale: "r", Assignments: []work.DesignAssignment{{ID: "reader", Basis: "b"}}}
	offer, err := s.OfferDraft(agent("architect"), draft)
	must(err)
	review, err := s.ReviewComparison(manager, work.Comparison{Revision: offer.Revision, Assignment: "reader", Decision: "release", Reason: "r", Evidence: "e"})
	must(err)
	_, launch, err := s.TakeDesign(offer.Revision, "reader", review.Ref, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, agent("designer")))
	design, err := s.OfferFunctional(agent("designer"), work.FunctionalDesign{Review: review.Ref, Design: "d", Trace: "t", Planning: "p", Stages: []work.FunctionalStage{{Stage: "read", Criteria: "c"}}})
	must(err)
	judge := func(previous, decision string) string {
		t.Helper()
		r, err := s.ReviewPlanning(manager, work.Comparison{Revision: design.Output, Assignment: design.PlanningJob, Previous: previous, Decision: decision, Reason: decision + previous, Evidence: "e"})
		must(err)
		return r.Ref
	}
	request := work.PlanningRequest{Job: design.PlanningJob, Output: design.Output, Release: judge("", "release")}
	launch, err = s.TakeFirstPlanning(request, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, agent("planner")))
	plan, err := s.RecordPlan(agent("planner"), work.ImplementationPlan{PlanningRequest: request, Sequence: "any", Verification: "v", Tickets: []work.PlannedTicket{
		{Ticket: "T", Stage: "read", Title: "Title T", Description: "d", Size: "small"}, {Ticket: "U", Stage: "read", Title: "Title U", Description: "d", Size: "small"}}})
	must(err)
	must(s.SetAllowance(manager, "two", 2))

	dir, err := p.ExistingOperations()
	must(err)
	authority, queue := filepath.Join(home, "authority.git"), filepath.Join(home, "queue")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", authority, "-c", "user.name=x", "-c", "user.email=x@example.invalid"}, args...)...)
		out, err := cmd.Output()
		must(err)
		return strings.TrimSpace(string(out))
	}
	must(os.Mkdir(queue, 0700))
	must(exec.Command("git", "init", "-q", "--bare", authority).Run())
	settings, err := json.Marshal(map[string]string{"Authority": authority, "QueueState": queue})
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0600))

	begin := func(ticket string) work.Attempt {
		t.Helper()
		order, err := s.Detail(agent("planner"), work.TicketDetail{Ticket: ticket, Plans: []string{plan.Revision}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
		must(err)
		a, err := s.Take(ticket, order.Revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: filepath.Join(home, ticket), Base: "main", Session: agent("worker-" + ticket)}))
		return a.Attempt
	}
	submit := func(a work.Attempt) work.Landing {
		t.Helper()
		_, err := s.Record(work.Submission{Attempt: a, Revision: "commit", Run: "run"}, "notes")
		must(err)
		l, _, err := s.BeginLanding(a)
		must(err)
		return l
	}
	land := func(a work.Attempt, failure string) {
		t.Helper()
		must(s.Observe(a, work.Observation{Base: "base", QueueID: "q", Combined: "main-" + a.Ticket, Evidence: "e", Failure: failure}))
	}
	// tell does what a look would: everybody hears what is due, and takes it.
	tell := func(facts ...string) {
		t.Helper()
		judged, err := s.Judgments()
		must(err)
		for _, f := range facts {
			judged = append(judged, work.Judgment{To: work.Coordinator, Fact: f})
		}
		for _, j := range judged {
			_, err = s.Tell(agent(j.To), j.Fact, "news")
			must(err)
		}
		held, err := s.Pending(agent("coordinator"))
		must(err)
		for _, m := range held {
			must(s.Accept(agent("coordinator"), []int64{m.ID}))
		}
	}

	one, two := begin("T"), begin("U")
	lock, err := os.Create(filepath.Join(dir, "ticket-T.lock"))
	must(err)
	defer lock.Close()
	must(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
	stream := submit(two).Stream
	commit := git("commit-tree", "-m", "x", git("hash-object", "-w", "-t", "tree", "/dev/null"))
	git("update-ref", "refs/queue/"+stream+"/id", commit)
	page("Production is running. Implementer places taken", "An implementer is working on it since", "It waits for its turn in the merge queue.")
	began := time.Now()
	train := fmt.Sprintf(`{"items":[{"request":{"stream":%q},"tip":%q,"tests_started":%q}]}`, stream, commit, began.Format(time.RFC3339))
	must(os.WriteFile(filepath.Join(queue, "train.json"), []byte(train), 0600))
	page("The merge queue is checking it since " + began.Format("15:04"))
	must(os.Remove(filepath.Join(queue, "train.json")))
	git("update-ref", "-d", "refs/queue/"+stream+"/id")
	must(lock.Close())

	submit(one)
	land(one, "")
	land(two, "merge-conflict")
	tell()
	page(stopped, `Say how the ticket "Title U" goes on.`) // The coordinator does not know.
	tell("refused U/1")
	page(decide)
	again, err := s.Correct(agent("coordinator"), two, "a mistake")
	must(err)
	submit(again.Attempt)
	land(again.Attempt, "")
	page(stopped, `Judge the stage "read".`)
	tell()
	page(decide)

	_, err = s.Assess(agent("coordinator"), work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: design.Output}, IntegratedVersion: "main-U", Evidence: "e"},
		work.Coverage{Version: "main-U", Publications: map[string]string{"T": "main-T", "U": "main-U"}})
	must(err)
	inv, err := work.Inspect(p)
	must(err)
	for _, r := range inv.Reviews {
		call, err := s.PrepareReview(r.ReviewJob, []string{"main-U"})
		must(err)
		launch, err = s.TakeReview(call, t.TempDir())
		must(err)
		must(s.AttachInitial(launch, agent(r.Kind)))
		_, err = s.RecordReview(agent(r.Kind), work.ReviewReport{ReviewJob: r.ReviewJob, Evidence: "looked"})
		must(err)
	}
	page(finished + " Not everybody has been told of it yet. To tell them: gui2 continue")
	tell()
	page(finished + " Nobody is working and nothing waits.")
	must(os.Rename(queue, queue+"-away"))
	page(finished, "The merge queue could not be read: "+queue+" is missing.")
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Authorty":"x"}`), 0600))
	page(finished, "The merge queue could not be read: "+dir) // A long reason is cut short.

	// A design that is released again gives nobody anything to do.
	draft.Previous = offer.Revision
	draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "b"})
	_, err = s.OfferDraft(agent("architect"), draft)
	must(err)
	tell()
	page(decide)
	judge(judge(request.Release, "hold"), "release")
	page(decide, `Release the part "editor"`)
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
