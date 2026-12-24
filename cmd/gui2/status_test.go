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
	"strings"
	"syscall"
	"testing"
	"time"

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
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: agent("worker-" + ticket)}))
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
	lock, err := os.Create(filepath.Join(dir, fmt.Sprintf("ticket-%x.lock", sha256.Sum256([]byte("T")))))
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

	// The planner has to compare its plan with the design that was released again.
	draft.Previous = offer.Revision
	draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "b"})
	_, err = s.OfferDraft(agent("architect"), draft)
	must(err)
	tell()
	page(decide)
	judge(judge(request.Release, "hold"), "release")
	page(stopped, `Release the part "editor"`)
}
