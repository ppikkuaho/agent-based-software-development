package main

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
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
// and a project that has no records yet. And a part that cannot be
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
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0600))
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	// What a build before this one left.
	_, err = db.Exec(`DROP TABLE assignment_changes; CREATE VIEW withdrawn AS SELECT ticket FROM tickets`)
	must(err)
	page("Architect Starts when production continues", "could not be read")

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
// unfinished. Who works is read from locks; if they change, a wrong answer looks like an ordinary one.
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
		r, err := s.ReserveInitial(job, t.TempDir())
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
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0600))

	begin := func(ticket string) work.Attempt {
		t.Helper()
		order, err := s.Detail(agent("planner"), work.TicketDetail{Ticket: ticket, Plans: []string{plan.Revision}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
		must(err)
		a, err := s.Take(ticket, order.Revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: filepath.Join(home, ticket), Base: "main", Session: agent("worker-" + ticket)}))
		return a.Attempt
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
	turn := func(ticket string) *os.File {
		t.Helper()
		lock, err := os.Create(filepath.Join(dir, "ticket-"+ticket+".lock"))
		must(err)
		t.Cleanup(func() { lock.Close() })
		must(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
		return lock
	}
	must(s.Pause(manager, true))
	const paused = "Nothing new starts, is merged or is told until the manager resumes it. "
	page(paused + "Nobody is working. To talk to the manager:")
	lock := turn("T")
	page(paused + "Running agents finish their turn and still take messages. Still working: 1 agent. To talk")
	other := turn("U")
	page(paused + "Running agents finish their turn and still take messages. Still working: 2 agents. To talk")
	must(other.Close())
	must(s.Pause(manager, false))
	change, err := s.Submit(work.Merge{Attempt: two, Who: "worker-U", Revision: "commit"})
	must(err)
	page("Production is running. Implementer places taken", "An implementer is working on it since", "Title U Submitted by its implementer at")
	must(lock.Close())
	// The agent of T outlives its runner. That continues nothing.
	state := filepath.Join(home, "sessions", "worker-T", ".state")
	must(os.MkdirAll(state, 0700))
	process, err := project.Lock(filepath.Join(state, "session.lock"))
	must(err)
	page(stopped, "Title T An implementer is working on it since")
	must(process.Close())

	worktest.Land(t, s, one, "main-T")
	must(s.EndTry(*change, work.MergeAnswer{Outcome: work.NotMerged, Commit: "commit"}))
	page(stopped, "Title U Given to an implementer")
	worktest.Land(t, s, two, "main-U")
	page(stopped, `Judge the stage "read".`)
	tell()
	page(decide)

	_, err = s.Assess(agent("coordinator"), work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: design.Output}, IntegratedVersion: "main-U", Evidence: "e"}, []string{"main-U", "main-T"})
	must(err)
	inv, err := work.Inspect(p)
	must(err)
	var found work.FindingRef
	for _, r := range inv.Reviews {
		call, err := s.PrepareReview(r.ReviewJob, []string{"main-U"})
		must(err)
		launch, err = s.TakeReview(call, t.TempDir())
		must(err)
		must(s.AttachInitial(launch, agent(r.Kind)))
		report := work.ReviewReport{ReviewJob: r.ReviewJob, Evidence: "looked"}
		if r.Kind == work.CodeReview {
			report.Findings = []work.Finding{{Condition: "one", Evidence: "e", Consequence: "c"}, {Condition: "two", Evidence: "e", Consequence: "c"}}
		}
		receipt, err := s.RecordReview(agent(r.Kind), report)
		must(err)
		found.Report = receipt.Revision // the code review comes last
	}
	latest := map[int]string{}
	conclude := func(who string, number int, disposition string) {
		t.Helper()
		found.Number = number
		d, err := s.DecideFinding(agent(who), work.FindingDecision{FindingRef: found, Previous: latest[number], Disposition: disposition, Reason: "r"})
		must(err)
		latest[number] = d.Revision
	}
	// The page names who decided, not whose the finding was before.
	conclude("manager", 1, "investigate")
	conclude("coordinator", 2, "refer")
	conclude("coordinator", 2, "investigate")
	page(`"one" The manager is having it investigated.`, `"two" The coordinator is having it investigated.`)
	conclude("coordinator", 1, "dismiss")
	conclude("manager", 2, "defer") // It is decided, so it is not open.
	page(finished + " Not everybody has been told of it yet. To tell them: gui2 continue")
	tell()
	page(finished + " Nobody is working and nothing waits.")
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
