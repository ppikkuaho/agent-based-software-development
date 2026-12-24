package work_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// production is a project with a planner and a coordinator, the released
// designs of the stages read and edit, which needs read, and no plan.
type production struct {
	t                    *testing.T
	p                    project.Project
	s                    *work.Store
	planner, coordinator project.Session
	read, edit           work.PlanningRequest
}

func producing(t *testing.T) production {
	t.Helper()
	p, s, read, edit := planningPair(t)
	f := production{t, p, s, project.Session{Home: p.Manager.Home, ID: "planner"}, project.Session{Home: p.Manager.Home, ID: "coordinator"}, read, edit}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	f.must(err)
	f.must(s.AttachInitial(first, f.planner))
	inv, err := work.Inspect(p)
	f.must(err)
	role, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
	f.must(err)
	f.must(s.AttachInitial(role, f.coordinator))
	return f
}

func (f production) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// plan records a plan with tickets written as "ID needed-ticket ...".
func (f production) plan(r work.PlanningRequest, stage, previous string, tickets ...string) string {
	f.t.Helper()
	plan := work.ImplementationPlan{PlanningRequest: r, Previous: previous, Sequence: "any", Verification: "show"}
	for _, line := range tickets {
		w := strings.Fields(line)
		plan.Tickets = append(plan.Tickets, work.PlannedTicket{Ticket: w[0], Stage: stage, Title: "Title " + w[0], Description: w[0], Size: "small", Requires: w[1:]})
	}
	recorded, err := f.s.RecordPlan(f.planner, plan)
	f.must(err)
	return recorded.Revision
}

func (f production) order(plan, ticket string, stages ...work.StageRef) string {
	f.t.Helper()
	r, err := f.s.Detail(f.planner, work.TicketDetail{Ticket: ticket, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify", RequiresStages: stages})
	f.must(err)
	return r.Revision
}

func (f production) start(ticket, revision string) work.Target {
	f.t.Helper()
	a, err := f.s.Take(ticket, revision)
	f.must(err)
	target := work.Target{Attempt: a.Attempt, Root: f.t.TempDir(), Base: "main", Session: project.Session{Home: f.p.Manager.Home, ID: "worker-" + ticket}}
	f.must(f.s.Attach(target))
	return target
}

func (f production) land(a work.Attempt) {
	f.t.Helper()
	worktest.Land(f.t, f.s, a, "main-"+a.Ticket)
}

func (f production) review(r work.PlanningRequest, previous, decision string) string {
	f.t.Helper()
	d, err := f.s.ReviewPlanning(f.p.Manager, work.Comparison{Revision: r.Output, Assignment: r.Job, Previous: previous, Decision: decision, Reason: "after " + previous, Evidence: "checked"})
	f.must(err)
	return d.Ref
}

func (f production) report(job work.ReviewJob, session string, findings ...work.Finding) string {
	f.t.Helper()
	call, err := f.s.PrepareReview(job, []string{job.IntegratedVersion, "main-T"})
	f.must(err)
	r, err := f.s.TakeReview(call, f.t.TempDir())
	f.must(err)
	actor := project.Session{Home: f.p.Manager.Home, ID: session}
	f.must(f.s.AttachInitial(r, actor))
	receipt, err := f.s.RecordReview(actor, work.ReviewReport{ReviewJob: job, Evidence: "looked", Findings: findings})
	f.must(err)
	return receipt.Revision
}

// contents is every file of the project's records, and whether it is there.
func contents(t *testing.T, p project.Project) string {
	t.Helper()
	dir, err := p.ExistingOperations()
	if errors.Is(err, fs.ErrNotExist) {
		return "none"
	}
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			fmt.Fprintln(h, path)
			return err
		}
		data, err := os.ReadFile(path)
		fmt.Fprintf(h, "%s %x\n", path, sha256.Sum256(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ask puts a question to a snapshot and checks that the project did not change.
func ask[T any](t *testing.T, p project.Project, question func(*work.Store) (T, error)) T {
	t.Helper()
	before := contents(t, p)
	s, err := work.Snapshot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	answer, err := question(s)
	if err != nil {
		t.Fatal(err)
	}
	if contents(t, p) != before {
		t.Fatal("a question changed the project")
	}
	return answer
}

func (f production) stage(r work.PlanningRequest, name string) work.StageProgress {
	f.t.Helper()
	return ask(f.t, f.p, func(s *work.Store) (work.StageProgress, error) {
		return s.StageProgress(work.StageRef{Stage: name, Revision: r.Output})
	})
}

// waits checks the order's reason, and that the real claim agrees.
func (f production) waits(ticket, revision, needs, name string, refusal error) {
	f.t.Helper()
	orders := ask(f.t, f.p, (*work.Store).Orders).Orders
	i := slices.IndexFunc(orders, func(o work.OrderProgress) bool { return o.Ticket == ticket })
	if i < 0 || orders[i].Needs != needs || orders[i].Name != name || orders[i].Title != "Title "+ticket {
		f.t.Fatalf("want %s %q for %s, got %+v", needs, name, ticket, orders)
	}
	if refusal != nil {
		if _, err := f.s.Take(ticket, revision); !errors.Is(err, refusal) {
			f.t.Fatal("the real claim says", err)
		}
	}
}

// decisions checks everything that is open, as "who: kind name".
func decisions(t *testing.T, p project.Project, want ...string) {
	t.Helper()
	var got []string
	for _, d := range ask(t, p, (*work.Store).Decisions) {
		got = append(got, strings.TrimSpace(d.To+": "+d.Kind+" "+d.Name))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("open decisions\n got %q\nwant %q", got, want)
	}
}

// Asking must not convert or touch the project, which a newer build would
// otherwise do under the one that is running it.
func TestAskingLeavesTheProjectAsItIs(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	f.order(f.plan(f.read, "read", "", "T"), "T")
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()
	// What a build before this one left: no table for changed assignments or
	// taken tickets, and an older view.
	_, err = db.Exec(`DROP TABLE assignment_changes; DROP TABLE taken;
 CREATE VIEW withdrawn AS SELECT ticket FROM tickets`)
	f.must(err)
	f.waits("T", "", "", "", nil)
	if a := ask(t, f.p, (*work.Store).Progress); len(a) != 2 || a[0].State != work.Planned || a[0].Stages[0].Tickets != 1 || a[1].State != work.BeingPlanned {
		t.Fatal(a)
	}
	ask(t, f.p, (*work.Store).Inspect)
	ask(t, f.p, (*work.Store).Duties)

	// A copy is made while others record, and none of them is refused.
	stop, wrote := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				wrote <- nil
				return
			default:
				if _, err := db.Exec(`UPDATE project_control SET paused=1-paused`); err != nil {
					wrote <- err
					return
				}
			}
		}
	}()
	var slowest time.Duration
	for range 30 {
		began := time.Now()
		s, err := work.Snapshot(f.p)
		f.must(err)
		slowest = max(slowest, time.Since(began))
		_, err = s.Orders()
		f.must(err)
		f.must(s.Close())
	}
	close(stop)
	f.must(<-wrote)
	t.Log("slowest copy", slowest)

	unused, err := project.Establish(project.Session{Home: f.p.Manager.Home, ID: "other"}, "unused", filepath.Join(t.TempDir(), "unused"))
	f.must(err)
	if inv := ask(t, unused, (*work.Store).Inspect); inv.Entry != nil || contents(t, unused) != "none" {
		t.Fatal("asking began production")
	}
	f.must(os.WriteFile(filepath.Join(dir, "work.sqlite"), []byte(strings.Repeat("not a database ", 100)), 0600))
	if _, err = work.Snapshot(f.p); err == nil {
		t.Fatal("a broken database looks like a project")
	}
}

// Whoever reads that the disk is full frees space. With enough of it, SQLite's
// own reason has to stay.
func TestAMissingFolderIsNoFullDisk(t *testing.T) {
	f := producing(t)
	dir, err := f.p.ExistingOperations()
	f.must(err)
	file := filepath.Join(dir, "work.sqlite")
	f.must(f.s.Close())
	f.must(os.Remove(file))
	f.must(os.Symlink(filepath.Join(dir, "missing", "work.sqlite"), file))
	if _, err = work.Open(f.p); err == nil || !strings.HasPrefix(err.Error(), "unable to open database file") {
		t.Fatal(err)
	}
}

// Whoever reads why an order waits acts on it. So the reason is that of the
// claim itself, not of a second version of its rules.
func TestAnOrderWaitsForWhatItsClaimSays(t *testing.T) {
	f := producing(t)
	reader := f.plan(f.read, "read", "", "T", "V T", "W")
	f.must(f.s.AssignPlanning(f.edit))
	editor := f.plan(f.edit, "edit", "", "E")
	one, two := f.order(reader, "T"), f.order(reader, "V")
	three := f.order(editor, "E", work.StageRef{Stage: "read", Revision: f.read.Output})
	if o := ask(t, f.p, (*work.Store).Orders); !slices.Equal(o.Unordered, []string{"Title W"}) || o.Slots != nil {
		t.Fatal(o)
	}
	four := f.order(reader, "W")
	f.waits("T", one, work.NeedsNumber, "", work.ErrAuthority)
	decisions(t, f.p, "manager: slots")
	f.must(f.s.SetAllowance(f.p.Manager, "none", 0))
	f.waits("T", one, work.NeedsNumber, "", work.ErrCapacity)
	decisions(t, f.p, "manager: slots")
	f.must(f.s.SetAllowance(f.p.Manager, "one", 1))
	decisions(t, f.p)
	f.waits("T", "", "", "", nil)
	f.waits("V", two, work.NeedsTicket, "Title T", work.ErrDependency)
	f.waits("E", three, work.NeedsTicket, "Title T", work.ErrDependency)
	f.waits("W", "", work.NeedsImplementer, "", nil) // T comes first and takes the only place.
	f.must(f.s.Pause(f.p.Manager, true))
	for ticket, revision := range map[string]string{"T": one, "V": two, "W": four, "E": three} {
		f.waits(ticket, revision, work.NeedsResume, "", work.ErrPaused)
	}
	f.must(f.s.Pause(f.p.Manager, false))
	f.start("T", one)
	f.waits("W", four, work.NeedsImplementer, "", work.ErrCapacity)
	if o := ask(t, f.p, (*work.Store).Orders); o.Taken != 1 || *o.Slots != 1 {
		t.Fatal(o)
	}
	again := work.ImplementationPlan{PlanningRequest: f.read, Previous: reader, Sequence: "any", Verification: "show"}
	for _, id := range []string{"T", "V", "W"} {
		again.Tickets = append(again.Tickets, work.PlannedTicket{Ticket: id, Stage: "read", Title: "Title " + id, Description: id, Size: "small"})
	}
	again.Tickets[1].Requires = []string{"T"}
	again.Tickets[2].Description = "something else"
	second, err := f.s.RecordPlan(f.planner, again)
	f.must(err)
	f.waits("W", four, work.NeedsNewOrder, "", work.ErrStale)
	// A plan may drop an ordered ticket. Nobody renews that order.
	again.Previous, again.Tickets = second.Revision, again.Tickets[:2]
	_, err = f.s.RecordPlan(f.planner, again)
	f.must(err)
	if o := ask(t, f.p, (*work.Store).Orders); len(o.Orders) != 2 || o.Orders[0].Ticket != "V" || o.Orders[1].Ticket != "E" || len(o.Unordered) != 0 {
		t.Fatal("a dropped ticket still waits, or another does not", o)
	}
}

// What waits for a decision is there until it is decided and no longer.
func TestDesignsWaitForTheManagerUntilDecided(t *testing.T) {
	p, s, architect, _, draft, first, _, reader := offeredDesign(t)
	f := production{t: t, p: p, s: s}
	state := func(want ...string) {
		t.Helper()
		var got []string
		for _, a := range ask(t, p, (*work.Store).Progress) {
			got = append(got, a.Name+" "+a.State)
		}
		if !slices.Equal(got, want) {
			t.Fatal("got", got, "want", want)
		}
	}
	read := work.PlanningRequest{Job: reader.PlanningJob, Output: reader.Output}
	decisions(t, p, "manager: designed reader")
	held := f.review(read, "", "hold")
	decisions(t, p, "manager: design held reader")
	returned := f.review(read, held, "return")
	decisions(t, p)
	state("reader " + work.DesignReturned)
	f.review(read, returned, "release")
	decisions(t, p)
	state("reader " + work.BeingPlanned)

	draft.Previous = first.Revision
	draft.Assignments = append(draft.Assignments, work.DesignAssignment{ID: "editor", Basis: "editor input"})
	next, err := s.OfferDraft(architect, draft)
	f.must(err)
	var last work.DesignReview
	decide := func(decision string) {
		t.Helper()
		last, err = s.ReviewComparison(p.Manager, work.Comparison{Revision: next.Revision, Assignment: "editor", Previous: last.Ref, Decision: decision, Reason: decision, Evidence: "checked"})
		f.must(err)
	}
	decisions(t, p, "manager: undecided editor")
	decide("hold")
	decisions(t, p, "manager: held editor")
	decide("return")
	state("reader "+work.BeingPlanned, "editor "+work.Returned)
	decide("release")
	decisions(t, p)
	state("reader "+work.BeingPlanned, "editor "+work.WaitsDesigner)
	_, _, err = s.TakeDesign(next.Revision, "editor", last.Ref, t.TempDir())
	f.must(err)
	state("reader "+work.BeingPlanned, "editor "+work.BeingDesigned)
}

// Worktrees are deleted by the rule for a closed stage, and people read from it
// that nothing is left to do. Each thing that is open must keep it from closing.
func TestStageIsClosedOnlyWhenNothingOfItIsOpen(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 2))
	reader := f.plan(f.read, "read", "", "T")
	stands := func(state string, open ...string) {
		t.Helper()
		p := f.stage(f.read, "read")
		var got []string
		for _, o := range p.Open {
			got = append(got, strings.TrimSpace(o.Kind+" "+o.Name))
		}
		if p.State != state || !slices.Equal(got, open) {
			t.Fatalf("got %s %q, want %s %q", p.State, got, state, open)
		}
	}
	ticket := func(state, detail string) work.TicketProgress {
		t.Helper()
		all := ask(t, f.p, (*work.Store).Tickets)
		if len(all) != 1 || all[0].State != state || all[0].Detail != detail {
			t.Fatalf("want %s %q, got %+v", state, detail, all)
		}
		return all[0]
	}
	stands(work.Planned, "acceptance", "ticket Title T")
	target := f.start("T", f.order(reader, "T"))
	ticket(work.Assigned, "")
	question, err := f.s.Send(target.Session, "planner", 0, "which one?")
	f.must(err)
	_, err = f.s.Wait(target)
	f.must(err)
	if asked := ticket(work.Asking, ""); *asked.WaitsFor != (work.Party{Role: work.Planner}) {
		t.Fatal(asked.WaitsFor)
	}
	answer, err := f.s.Send(f.planner, "", question.ID, "this one")
	f.must(err)
	f.must(f.s.Accept(target.Session, []int64{answer.ID}))
	stands(work.InWork, "acceptance", "ticket Title T")

	// A hold stops the ticket. After the next release nobody has to decide.
	held := f.review(f.read, f.read.Release, "hold")
	ticket(work.Halted, `the design "reader" is held`)
	decisions(t, f.p, "manager: design held reader")
	release := f.review(f.read, held, "release")
	ticket(work.Assigned, "")
	decisions(t, f.p)

	// While the change is in line the ticket is submitted. Refused, it is still
	// with its implementer, and nobody has to decide.
	change, err := f.s.Submit(work.Merge{Attempt: target.Attempt, Who: "worker", Revision: "commit"})
	f.must(err)
	ticket(work.Submitted, "")
	f.must(f.s.EndTry(*change, work.MergeAnswer{Outcome: work.NotMerged, Commit: "commit"}))
	ticket(work.Assigned, "")
	decisions(t, f.p)
	f.land(target.Attempt)
	// ripe is told once, and once more only after a hold.
	ripe := func(want bool) {
		t.Helper()
		for _, want := range []bool{want, false} {
			due := judged(t, f.s, work.Assessable)
			if len(due) != 1 {
				t.Fatal(due)
			}
			if told, err := f.s.Tell(f.coordinator, due[0].Fact, "judge"); told != want || err != nil {
				t.Fatal(told, want, err)
			}
		}
	}
	ripe(true) // Held and released before: that is no reason to tell it twice.
	// The page must not ask for a judgment that would be refused.
	held = f.review(f.read, release, "hold")
	stands(work.InWork, "acceptance")
	if told := judged(t, f.s, work.Assessable); len(told) != 0 {
		t.Fatal(told)
	}
	if h := ask(t, f.p, (*work.Store).History); h.Stages[0].Merged.IsZero() {
		t.Fatal("a hold hides when the stage was merged")
	}
	release = f.review(f.read, held, "release")
	stands(work.Ripe, "acceptance")
	ripe(true)
	release = f.review(f.read, release, "release")
	ripe(false) // Without a hold.
	decisions(t, f.p, "coordinator: assessable read")
	ref := work.StageRef{Stage: "read", Revision: f.read.Output}
	_, err = f.s.Assess(f.coordinator, work.StageAssessment{StageRef: ref, IntegratedVersion: "main-T", Evidence: "shown"}, work.Coverage{Version: "main-T", Publications: map[string]string{"T": "main-T"}})
	f.must(err)
	decisions(t, f.p)
	stands(work.Accepted, "review functional-qa", "review code-review")

	inv, err := work.Inspect(f.p)
	f.must(err)
	f.report(inv.Reviews[0].ReviewJob, "qa")
	stands(work.Accepted, "review code-review")
	report := f.report(inv.Reviews[1].ReviewJob, "code", work.Finding{Condition: "last line", Evidence: "lost", Consequence: "missing"})
	reviewer := project.Session{Home: f.p.Manager.Home, ID: "code"}
	stands(work.Accepted, "finding last line")
	decisions(t, f.p, "coordinator: finding undecided read")
	previous := ""
	decide := func(actor project.Session, disposition string) string {
		t.Helper()
		d := work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Previous: previous, Disposition: disposition, Reason: "after " + previous}
		if disposition == "correct" {
			d.ClosingCondition = "the last line is there"
		}
		r, err := f.s.DecideFinding(actor, d)
		f.must(err)
		previous = r.Revision
		return previous
	}
	fix := func(ticket string) (string, string) {
		t.Helper()
		o, err := f.s.IssueFix(f.coordinator, work.FixRequest{Decision: previous, Ticket: ticket, Title: "Title " + ticket, Goal: "keep it", Boundaries: "reader", Sources: "notes", Verification: "read"})
		f.must(err)
		return previous, o.Revision
	}
	recheck := func(decision, ticket, result string) {
		t.Helper()
		_, err := f.s.RecordRecheck(reviewer, work.Recheck{Decision: decision, IntegratedVersion: "main-" + ticket, Result: result, ConditionEvidence: "read", AffectedBehavior: "none"})
		f.must(err)
	}
	decide(f.coordinator, "investigate")
	stands(work.Accepted, "finding last line")
	decisions(t, f.p, "coordinator: under investigation read")
	for _, ends := range []string{"dismiss", "defer", "close"} {
		decide(f.coordinator, ends)
		stands(work.Closed)
		decisions(t, f.p)
	}
	decide(f.coordinator, "correct") // taken up again
	stands(work.Accepted, "finding last line")
	decisions(t, f.p, "coordinator: correction not ordered read")
	decision, revision := fix("F")
	decisions(t, f.p)
	stands(work.Accepted, "ticket Title F", "finding last line")
	f.land(f.start("F", revision).Attempt)
	stands(work.Accepted, "finding last line") // The reviewer has to look first.
	if d := ask(t, f.p, (*work.Store).Duties); !slices.ContainsFunc(d, func(d work.Duty) bool {
		return d.Party == work.Party{Role: work.CodeReview, About: "read"} && d.Decision == decision && d.Since != ""
	}) {
		t.Fatal(d)
	}
	recheck(decision, "F", "unresolved")
	stands(work.Accepted, "finding last line")
	decisions(t, f.p, "coordinator: correction did not meet the condition read")
	decide(f.coordinator, "correct")
	decision, revision = fix("G")
	f.land(f.start("G", revision).Attempt)
	recheck(decision, "G", "met")
	stands(work.Closed)
	decisions(t, f.p)

	// A correction that never started and was given up is no open ticket.
	decide(f.coordinator, "correct")
	fix("H")
	decide(f.coordinator, "refer")
	stands(work.Accepted, "finding last line")
	decisions(t, f.p, "manager: referred to the manager read")
	decide(f.p.Manager, "correct")
	decisions(t, f.p, "coordinator: correction not ordered read")
	_, revision = fix("K")
	f.start("K", revision)
	held = f.review(f.read, release, "hold")
	f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "K", Reason: "the wrong way"}, false))
	f.review(f.read, held, "release")
	stands(work.Accepted, "finding last line") // A withdrawn ticket is not open, its finding is.
	decisions(t, f.p, "manager: correction withdrawn read")
	decide(f.p.Manager, "dismiss")
	stands(work.Closed)

	job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: ref, IntegratedVersion: "main-T"}, Key: "later", Assignment: "look again"}, []string{"main-T"})
	f.must(err)
	stands(work.Accepted, "review code-review")
	f.report(job, "later")
	stands(work.Closed)

	// The summary takes its figures from the history, whose queries run only when
	// somebody asks. Nothing else notices that one is broken or wrong.
	h := ask(t, f.p, (*work.Store).History)
	var got []string
	for _, k := range h.Tickets {
		text := fmt.Sprintf("%s correction=%t merged=%t withdrawn=%t", k.Title, k.Correction, k.Merged && !k.Completed.IsZero(), !k.Withdrawn.IsZero())
		for _, a := range k.Attempts {
			text += fmt.Sprintf(" %d:%s", a.Number, a.Failure)
		}
		for _, q := range k.Questions {
			text += fmt.Sprintf(" answered=%t", q.Answered.After(q.Asked))
		}
		got = append(got, text)
	}
	for _, k := range h.Rechecks {
		got = append(got, k.Correction+" "+k.Result)
	}
	for _, k := range h.Findings {
		got = append(got, strings.TrimSpace(k.Condition+" "+k.Disposition+" "+k.State))
	}
	for _, k := range h.Decisions[4:] { // after the releases of the fixture
		got = append(got, k.Kind+" "+k.Name+" "+k.Decision)
	}
	if want := []string{
		"Title T correction=false merged=true withdrawn=false 1: answered=true",
		"Title F correction=true merged=true withdrawn=false 1:",
		"Title G correction=true merged=true withdrawn=false 1:",
		"Title K correction=true merged=false withdrawn=true 1:",
		"Title F unresolved", "Title G met", "last line dismiss",
		"design reader hold", "design reader release", "design reader hold", "design reader release", "design reader release", "design reader hold", "design reader release",
	}; !slices.Equal(got, want) {
		t.Fatalf("history\n got %q\nwant %q", got, want)
	}
	if m := h.Merges; len(m) != 4 || m[0].Outcome != work.NotMerged || m[0].Ended.IsZero() || m[1].Ticket != "T" || m[1].Main != "main-T" {
		t.Fatalf("tries to get to main: %+v", m)
	}
	if k := h.Stages[0]; k.First.IsZero() || !k.Merged.After(k.First) || !k.Judged.After(k.Merged) || !k.Ended.After(k.Judged) {
		t.Fatalf("times of the stage: %+v", k)
	}
}

// An outcome that one place does not know must not count there as ended.
func TestEachOutcomeOfAFindingMeansTheSameEverywhere(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	f.land(f.start("T", f.order(f.plan(f.read, "read", "", "T"), "T")).Attempt)
	ref := work.StageRef{Stage: "read", Revision: f.read.Output}
	_, err := f.s.Assess(f.coordinator, work.StageAssessment{StageRef: ref, IntegratedVersion: "main-T", Evidence: "shown"}, work.Coverage{Version: "main-T", Publications: map[string]string{"T": "main-T"}})
	f.must(err)
	inv, err := work.Inspect(f.p)
	f.must(err)
	f.report(inv.Reviews[0].ReviewJob, "qa")
	d := work.FindingDecision{FindingRef: work.FindingRef{Report: f.report(inv.Reviews[1].ReviewJob, "code", work.Finding{Condition: "last line", Evidence: "lost", Consequence: "missing"}), Number: 1}, Reason: "r"}
	// Once referred, the finding waits for the manager, so that comes last.
	for _, c := range []struct {
		by                         project.Session
		outcome, stage, open, told string
	}{
		{f.coordinator, "investigate", work.Accepted, "coordinator: under investigation read", ""},
		{f.coordinator, "dismiss", work.Closed, "", ""},
		{f.coordinator, "defer", work.Closed, "", ""},
		{f.coordinator, "close", work.Closed, "", ""},
		{f.coordinator, "correct", work.Accepted, "coordinator: correction not ordered read", ""}, // It knows its own decision.
		{f.coordinator, "refer", work.Accepted, "manager: referred to the manager read", "referred manager"},
		{f.p.Manager, "investigate", work.Accepted, "manager: under investigation read", ""},
		{f.p.Manager, "correct", work.Accepted, "coordinator: correction not ordered read", "correct coordinator"},
		{f.p.Manager, "dismiss", work.Closed, "", ""},
	} {
		d.Disposition, d.ClosingCondition = c.outcome, ""
		if c.outcome == "correct" {
			d.ClosingCondition = "the last line is there"
		}
		r, err := f.s.DecideFinding(c.by, d)
		f.must(err)
		d.Previous = r.Revision
		if got := f.stage(f.read, "read").State; got != c.stage {
			t.Fatalf("%s: the stage is %s", c.outcome, got)
		}
		var open []string
		if c.open != "" {
			open = []string{c.open}
		}
		decisions(t, f.p, open...)
		told := ""
		for _, j := range append(judged(t, f.s, work.Referred), judged(t, f.s, work.ToCorrect)...) {
			told += j.Kind + " " + j.To
		}
		if told != c.told {
			t.Fatalf("%s: told %q", c.outcome, told)
		}
	}

	d.Disposition, d.ClosingCondition = "forget", ""
	if _, err = f.s.DecideFinding(f.p.Manager, d); err == nil {
		t.Fatal("an unknown outcome was recorded")
	}
	// Another build can have recorded one that this one does not know.
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()
	_, err = db.Exec(`UPDATE finding_decisions SET disposition='forget' WHERE revision=?`, d.Previous)
	f.must(err)
	_, stage := f.s.StageProgress(ref)
	_, page := f.s.Progress()
	_, open := f.s.OpenFindings()
	_, waits := f.s.Decisions()
	_, told := f.s.Judgments()
	for place, err := range map[string]error{"stage": stage, "progress": page, "findings": open, "decisions": waits, "told": told} {
		if err == nil || !strings.Contains(err.Error(), "forget") {
			t.Errorf("%s: an unknown outcome gave %v", place, err)
		}
	}
}
