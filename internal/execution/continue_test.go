//go:build go1.25

package execution

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// working is a project with one ticket, whose worker has the worktree root.
func working(t *testing.T, root string) (project.Project, *work.Store, work.Outstanding) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", root)
	must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	t.Cleanup(func() { s.Close() })
	a, err := s.Take("T", worktest.Production(t, p, s, 1)("T"))
	must(err)
	target := work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker"}, Root: root, Base: "base"}
	must(s.Attach(target))
	return p, s, work.Outstanding{Attempt: a.Attempt, Target: &target}
}

// repository makes one with a first commit. Without a main that can be read
// the watcher is not sure that everything stands still.
func repository(t *testing.T, folder string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", folder}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}

// planned is the same with a ticket of a design, which the manager decides on.
// The plan can have more tickets.
func planned(t *testing.T, root string, more ...work.PlannedTicket) (project.Project, *work.Store, work.Outstanding, func(decision string)) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", root)
	must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	t.Cleanup(func() { s.Close() })
	worktest.Production(t, p, s, 1)
	inv, err := work.Inspect(p)
	must(err)
	design := inv.ReleasedPlanning[0]
	planner := project.Session{Home: root, ID: "planner"}
	plan, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: work.PlanningRequest{Job: design.PlanningJob, Output: design.Output, Release: design.PlanningReview.Ref}, Sequence: "any", Verification: "show",
		Tickets: append([]work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "T", Description: "T", Size: "small"}}, more...)})
	must(err)
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "T", Plans: []string{plan.Revision}, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	must(err)
	a, err := s.Take("T", order.Revision)
	must(err)
	target := work.Target{Attempt: a.Attempt, Session: project.Session{Home: root, ID: "worker"}, Root: root, Base: "base"}
	must(s.Attach(target))
	previous := design.PlanningReview.Ref
	return p, s, work.Outstanding{Attempt: a.Attempt, Target: &target}, func(decision string) {
		t.Helper()
		review, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: design.Output, Assignment: design.PlanningJob, Previous: previous, Decision: decision, Reason: decision, Evidence: "after " + previous})
		must(err)
		previous = review.Ref
	}
}

// An agent that stops too early leaves its work undone, and nobody else sees it.
// It is reminded once, then the coordinator decides. Reminding it again without
// news would go on for ever. A hold stops it too, so it is reminded anew after the
// release. No other test has an agent that stops twice.
func TestStoppedAgentIsRemindedOnceForEachMessage(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a, decide := planned(t, root)
	dir, err := p.Operations()
	must(err)
	// Its next turn does nothing here.
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	must(os.WriteFile(lockPath(dir, root), nil, 0600))
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended, 9)}
	stops := func(told []string, coordinator int) { // There is none, so the manager hears it.
		t.Helper()
		for range 3 {
			must(w.attendTicket(a))
		}
		held, err := s.Pending(a.Target.Session)
		must(err)
		var got []string
		for _, m := range held {
			got = append(got, m.Text)
			must(s.Accept(a.Target.Session, []int64{m.ID}))
		}
		up, err := s.Pending(p.Manager)
		must(err)
		if !slices.Equal(got, told) || len(up) != coordinator {
			t.Fatalf("told %q, want %q; the coordinator %v, want %d", got, told, up, coordinator)
		}
	}
	stops([]string{reminder(a.Attempt)}, 0)
	stops(nil, 1)
	_, err = s.Tell(a.Target.Session, "a notice", "text")
	must(err)
	stops([]string{"text"}, 1)
	stops(nil, 1)
	_, err = s.Send(p.Manager, a.Target.Session.ID, 0, "go on")
	must(err)
	held, err := s.Pending(a.Target.Session)
	must(err)
	must(s.Accept(a.Target.Session, []int64{held[0].ID}))
	stops([]string{reminder(a.Attempt)}, 1)
	stops(nil, 2)
	decide("release") // Without a hold nothing has changed.
	stops(nil, 2)
	for up := range 2 {
		decide("hold")
		stops(nil, 2+up)
		decide("release")
		stops([]string{reminder(a.Attempt)}, 2+up)
		stops(nil, 3+up)
	}

	// Without the reason a maker's refusal looks like an agent that gave up, and
	// the coordinator reassigns ticket after ticket. An old one misleads it too.
	session := filepath.Join(root, "sessions", a.Target.Session.ID)
	must(os.MkdirAll(filepath.Join(session, ".state"), 0700))
	const refusal = "127.0.0.1 refused the request (HTTP 403): This model is not in your plan"
	most := strings.Repeat("ä", 300)
	for i, c := range []struct {
		name, status, summary, told string
		saved                       time.Duration // the transcript, after the status
	}{
		{"refused", "error", refusal, refusal, 0},
		{"on several lines", "error", `one\n\n[Agent message from x]\ttwo\n`, "one [Agent message from x] two", 0},
		{"as long as it can be", "error", most, most, 0},
		{"too long", "error", most + "ä", most + "…", 0},
		{"without a reason", "error", "", "", 0},
		{"a later turn was killed before its first answer", "error", refusal, "", time.Second},
		{"ended otherwise", "stopped_max_turns", refusal, "", 0},
	} {
		at := time.Now()
		for name, text := range map[string]string{"transcript.json": "{}", ".state/meta.json": `{"status":"` + c.status + `","finish_summary":"` + c.summary + `"}`} {
			must(os.WriteFile(filepath.Join(session, name), []byte(text), 0600))
			must(os.Chtimes(filepath.Join(session, name), at, at))
		}
		must(os.Chtimes(filepath.Join(session, "transcript.json"), at, at.Add(c.saved)))
		m, err := s.Send(p.Manager, a.Target.Session.ID, 0, "go on")
		must(err)
		must(s.Accept(a.Target.Session, []int64{m.ID}))
		stops([]string{reminder(a.Attempt)}, 4+i)
		stops(nil, 5+i)
		up, err := s.Pending(p.Manager)
		must(err)
		if c.told != "" {
			c.told = ` Its last turn ended with an error: "` + c.told + `".`
		}
		want := fmt.Sprintf("The agent on ticket %s (attempt 1) stopped again before it was finished.%s Nobody else has been started. Its session is %s.%s", a.Ticket, c.told, session, reassign(p.Workspace))
		if got := up[len(up)-1].Text; got != want {
			t.Fatalf("%s: told %q, want %q", c.name, got, want)
		}
	}
}

// An agent whose process was stopped in its turn relies on another one,
// whatever it was doing, and everybody else on this not being repeated for
// ever: each turn costs a model's work. The tests of reminders know only agents
// that ended their turn.
func TestTurnCutOffIsTakenUpOnce(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a := working(t, root)
	dir, err := p.Operations()
	must(err)
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2") // The next turn does nothing here.
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	worker := a.Target.Session
	state := filepath.Join(root, "sessions", worker.ID, ".state")
	must(os.MkdirAll(state, 0700))
	must(os.WriteFile(lockPath(dir, root), nil, 0600))
	must(remember(dir, lockPath(dir, root), "implementer", false, sessions.Headless{Home: root, Directory: root}, worker))
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
	// look says what each was told since the last one, and takes it.
	words := "Your process was stopped in the middle of your turn. Go on where you were."
	look := func(name string, agent, coordinator int) {
		t.Helper()
		for range 3 {
			must(w.resumeCut())
			must(w.attendTicket(a)) // A reminder would be a second word on the same stop.
		}
		for to, want := range map[project.Session]int{worker: agent, p.Manager: coordinator} { // There is no coordinator.
			held, err := s.Pending(to)
			must(err)
			if len(held) != want {
				t.Fatalf("%s: %s was told %v, want %d", name, to.ID, held, want)
			}
			for _, m := range held {
				if to == worker && m.Text != words || strings.Contains(m.Text, "an old reason") {
					t.Fatal(name, m.Text)
				}
				must(s.Accept(to, []int64{m.ID}))
			}
		}
	}
	busy, err := lockJob(lockPath(dir, root), work.ErrOwned)
	must(err)
	look("still at work", 0, 0)
	must(busy.Close())
	look("cut off before the first answer", 1, 0)
	must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"running","finish_summary":"an old reason"}`), 0600))
	look("cut off again", 0, 1)
	look("nobody has decided", 0, 0)
	m, err := s.Send(p.Manager, worker.ID, 0, "go on")
	must(err)
	must(s.Accept(worker, []int64{m.ID}))
	must(s.Pause(p.Manager, true))
	look("cut off after an answer, during a pause", 0, 0)
	must(s.Pause(p.Manager, false))
	look("after the pause", 1, 0)
	m, err = s.Send(p.Manager, worker.ID, 0, "go on")
	must(err)
	must(s.Accept(worker, []int64{m.ID}))

	// Another message sets off the next turn before the look. After that turn
	// nothing on disk shows the cut any more.
	session := filepath.Dir(state)
	output := filepath.Join(session, "log", "outputs", "t001_c1.txt")
	must(os.MkdirAll(filepath.Dir(output), 0700))
	for name, text := range map[string]string{
		output:                                    "$ sleep 100\n",
		filepath.Join(state, "session.lock"):      "",
		filepath.Join(session, "session.json"):    `{"id":"worker","cwd":"` + root + `","interactive":false}`,
		filepath.Join(session, "config.json"):     `{"model":"m","reasoning_effort":"e","workdir":"` + root + `"}`,
		filepath.Join(session, "transcript.json"): `{"items":[{}]}`,
		filepath.Join(root, "config.json"):        `{"provider":"claude"}`,
		filepath.Join(root, "freehand"): `#!/bin/sh
d=$FREEHAND_HOME/sessions/worker
echo '{"status":"idle"}' > "$d/.state/meta.json"
echo '{"type":"session","id":"worker","resumed":true,"path":"'"$d"'"}'
echo '{"type":"result","session":"'"$d"'","model":"m","status":"done"}'
`,
	} {
		must(os.WriteFile(name, []byte(text), 0700))
	}
	h := sessions.Headless{Binary: filepath.Join(root, "freehand"), Home: root, Directory: root, Model: "m", Effort: "e", Env: os.Environ(), Resume: &worker}
	cut := func() {
		t.Helper()
		must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"running"}`), 0600))
		must(os.WriteFile(filepath.Join(session, "log", "journal.jsonl"), []byte(`{"kind":"model_call"}{"kind":"tool_call","tool":"bash","turn":1}`), 0600))
	}
	turn := func(name string, want ...string) {
		t.Helper()
		cut()
		_, err := s.Tell(worker, name, "news")
		must(err)
		// This stand-in for Freehand leaves its messages to the test.
		if out, err := inputTurn(s, h, os.Stderr, noDoor); out == nil || out.Status != "done" {
			t.Fatal(name, out, err)
		}
		held, err := s.Pending(worker)
		must(err)
		var got []string
		for _, m := range held {
			got = append(got, m.Text)
			must(s.Accept(worker, []int64{m.ID}))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: was told %q, want %q", name, got, want)
		}
	}
	turn("a message was waiting", "news", words+" A command was running, and it may still be. "+output+" has its output so far.")
	must(w.resumeCut()) // The turn has ended, and there is nothing more to say.
	// A turn that ends during a pause leaves a late message to the end of the pause.
	_, err = s.Tell(worker, "late", "late")
	must(err)
	must(s.Pause(p.Manager, true))
	if out, err := inputTurn(s, h, os.Stderr, noDoor); out != nil || err != nil {
		t.Fatal("a turn during a pause", out, err)
	}
	must(s.Pause(p.Manager, false))
	if out, err := inputTurn(s, h, os.Stderr, noDoor); out == nil || err == nil { // It says that nobody took it.
		t.Fatal("no turn after the pause", out, err)
	}
	late, err := s.Pending(worker)
	must(err)
	if len(late) != 1 {
		t.Fatal("told", late)
	}
	must(s.Accept(worker, []int64{late[0].ID}))
	cut()
	look("that was the one restart", 0, 1)
	m, err = s.Send(p.Manager, worker.ID, 0, "go on")
	must(err)
	must(s.Accept(worker, []int64{m.ID}))
	must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "not needed"}, false))
	look("withdrawn", 0, 0)
	turn("a message was waiting after the withdrawal", "news")
}

// If the Mac stops between the reservation of a first start and the first sign
// of its conversation, nobody hears of it and nothing else repeats it. The other
// tests know starts that failed at once, whose own process records that. If the
// agent's process ends by itself that early, somebody hears of it, once.
func TestLostFirstStartIsMadeAgainOnce(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a, _ := planned(t, root)
	dir, err := p.Operations()
	must(err)
	for _, path := range []string{initialLock(dir, work.Planner), lockPath(dir, a.Target.Root)} { // At work, so that nobody reminds them.
		lock, err := lockJob(path, work.ErrOwned)
		must(err)
		defer lock.Close()
	}

	inv, err := work.Inspect(p)
	must(err)
	architect := project.Session{Home: root, ID: "architect"}
	offer, err := s.OfferDraft(architect, work.ArchitectureDraft{Job: inv.Entry.ArchitectureJob, Previous: inv.Architecture.Offer.Revision, Architecture: "and write", Trace: "map", Rationale: "why",
		Assignments: []work.DesignAssignment{{ID: "reader", Basis: "reader input"}, {ID: "writer", Basis: "writer input"}}})
	must(err)
	release, err := s.ReviewComparison(p.Manager, work.Comparison{Revision: offer.Revision, Assignment: "writer", Decision: "release", Reason: "matches", Evidence: "checked"})
	must(err)
	review, err := s.RequestCode(p.Manager, work.CodeRequest{Key: "look", Assignment: "look", StageVersion: work.StageVersion{
		StageRef: work.StageRef{Stage: "read", Revision: inv.ReleasedPlanning[0].Output}, IntegratedVersion: "main"}}, []string{"main"})
	must(err)
	reserve := map[string]func() error{
		inv.Entry.CoordinatorJob: func() error {
			_, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
			return err
		},
		"design-" + release.Ref: func() error {
			_, _, err := s.TakeDesign(offer.Revision, "writer", release.Ref, t.TempDir())
			return err
		},
		review.Job: func() error {
			call, err := s.PrepareReview(review, []string{"main"})
			if err == nil {
				_, err = s.TakeReview(call, t.TempDir())
			}
			return err
		},
	}
	in := work.ProposalInputs{Brief: "brief", Inputs: "inputs"}
	pair, err := s.PrepareProposals(architect, inv.Entry.ArchitectureJob, "interface", in)
	must(err)
	call, err := s.Proposal(architect, inv.Entry.ArchitectureJob, "interface", pair.First)
	must(err)
	_, err = s.ReserveProposal(call, t.TempDir())
	must(err)

	starts := oneLook(t, p, s)
	var due []string
	for job, take := range reserve {
		must(take())
		due = append(due, "job "+job)
	}
	starts(due...)

	bin, ran := t.TempDir(), filepath.Join(root, "ran")
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	must(os.WriteFile(filepath.Join(bin, "gui2-freehand"), []byte("#!/bin/sh\necho run >> '"+ran+"'\necho 'unknown effort' >&2\nexit 2\n"), 0700))
	r := Runner{Project: p, Bin: bin, Settings: Settings{Home: root}}
	for range 2 {
		for _, job := range []string{inv.Entry.CoordinatorJob, "design-" + release.Ref} {
			if err := r.Job(job); err == nil {
				t.Fatal(job, "started")
			}
		}
		starts(due...)
		_ = r.Delegate(architect, pair) // The first is reserved above.
	}
	runs, err := os.ReadFile(ran)
	must(err)
	if n := strings.Count(string(runs), "run"); n != 5 { // Each role twice and the second proposal once.
		t.Fatal("processes", n)
	}
	told, err := s.Pending(p.Manager) // There is no coordinator.
	must(err)
	for _, job := range []string{inv.Entry.CoordinatorJob, "design-" + release.Ref} {
		n := 0
		for _, m := range told {
			if strings.HasPrefix(m.Text, "Job "+job+" could not be started: ") && strings.Contains(m.Text, "exit status 2: unknown effort. Nothing is running") {
				n++
			}
		}
		if n != 1 {
			t.Fatal(job, "told", n, told)
		}
	}
	if slices.ContainsFunc(told, func(m work.Message) bool { return strings.Contains(m.Text, "could not be reached") }) {
		t.Fatal("told as out of reach", told)
	}

	// Now each is under way, without a sign of its conversation yet.
	for job, take := range reserve {
		lock, err := lockJob(initialLock(dir, job), work.ErrOwned)
		must(err)
		defer lock.Close()
		must(take())
	}
	starts()
	starts() // However long it takes.
	if _, err = s.ReserveProposal(call, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal("a lost proposal was given free", err)
	}
}

// oneLook gives a regular look of a new watcher that checks which jobs it starts.
func oneLook(t *testing.T, p project.Project, s *work.Store) func(want ...string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The watcher runs the gui2 beside its own program. This one only notes what it should start.
	self, err := os.Executable()
	must(err)
	command, calls := filepath.Join(filepath.Dir(self), "gui2"), filepath.Join(t.TempDir(), "calls")
	dir, err := p.Operations()
	must(err)
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\necho \"$1 $3\" >> '"+calls+"'\n"), 0700))
	return func(want ...string) {
		t.Helper()
		must(os.WriteFile(calls, nil, 0600))
		// In this bubble the clock jumps ahead whenever everybody only waits for
		// a time. While a gui2 it started runs, it stands still.
		synctest.Test(t, func(t *testing.T) {
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended, 9)}
			enough, asked := errors.New("one look is enough"), false
			_, err := w.run(func() (int64, error) {
				if asked {
					return 0, enough
				}
				asked = true
				return 0, nil
			})
			if !errors.Is(err, enough) {
				t.Fatal(err)
			}
			for range w.running {
				<-w.ended
			}
		})
		data, err := os.ReadFile(calls)
		must(err)
		got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		got = slices.DeleteFunc(got, func(line string) bool { return !strings.HasPrefix(line, "job ") })
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("started %q, want %q", got, want)
		}
	}
}

// The process that starts a role can be killed while its agent lives on. A
// second agent for the same job would then do the work twice.
func TestNobodyIsStartedBesideAnAgentThatOutlivesItsRunner(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := os.Getenv("TEST_RUNNER_ROOT") // This process is the runner.
	runner := root != ""
	if !runner {
		var err error
		root, err = filepath.EvalSymlinks(t.TempDir())
		must(err)
		t.Setenv("HOME", root)
		must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	}
	manager := project.Session{Home: root, ID: "manager"}
	p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
	must(err)
	if runner {
		must(Runner{Project: p, Bin: root, Settings: Settings{Home: root}}.Job(os.Getenv("TEST_RUNNER_JOB")))
		return
	}
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	brief, err := p.Retain("assignment")
	must(err)
	entry, err := s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	architect, err := s.ReserveInitial(entry.ArchitectureJob, t.TempDir())
	must(err)
	must(s.AttachInitial(architect, project.Session{Home: root, ID: "architect"}))
	dir, err := p.Operations()
	must(err)
	other, err := lockJob(initialLock(dir, entry.ArchitectureJob), work.ErrOwned) // At work, so that nobody reminds it.
	must(err)
	defer other.Close()

	// An agent that says nothing of its conversation until it may end, or until a test that was killed has lost its folder.
	here, end := filepath.Join(root, "here"), filepath.Join(root, "end")
	must(os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"provider":"claude"}`), 0600))
	must(os.WriteFile(filepath.Join(root, "gui2-freehand"), []byte("#!/bin/sh\ntouch '"+here+"'\nwhile test -d '"+root+"' && test ! -e '"+end+"'; do sleep 0.05; done\n"), 0700))
	until := func(what string, happened func() bool) {
		t.Helper()
		for began := time.Now(); !happened(); time.Sleep(20 * time.Millisecond) {
			if time.Since(began) > 30*time.Second {
				t.Fatal("not yet:", what)
			}
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "TEST_RUNNER_ROOT="+root, "TEST_RUNNER_JOB="+entry.CoordinatorJob)
	must(cmd.Start())
	defer os.WriteFile(end, nil, 0600)
	until("the agent runs", func() bool { _, err := os.Stat(here); return err == nil })
	starts := oneLook(t, p, s)
	must(cmd.Process.Kill())
	_ = cmd.Wait()
	starts()
	must(os.WriteFile(end, nil, 0600))
	until("the agent has ended", func() bool {
		busy, err := held(initialLock(dir, entry.CoordinatorJob))
		must(err)
		return !busy
	})
	starts("job " + entry.CoordinatorJob)
}

// If work stands still and nobody hears of it, it does so until a person looks.
// If somebody hears the same again and again, each time costs a turn. The tests of
// one agent that stopped do not see that everything stands.
func TestStandstillIsToldToTheCoordinatorThenTheManager(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a, _ := planned(t, root)
	dir, err := p.Operations()
	must(err)
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2") // The next turn does nothing here.
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\n"), 0700))
	inv, err := work.Inspect(p)
	must(err)
	coordinator := project.Session{Home: root, ID: "coordinator"}
	launch, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(launch, coordinator))
	must(os.WriteFile(lockPath(dir, root), nil, 0600))
	must(remember(dir, lockPath(dir, root), "implementer", false, sessions.Headless{Home: root, Directory: root}, a.Target.Session))
	// look is what two looks a minute apart tell, and says whether a third is needed.
	look := func(name string, waits bool, want map[project.Session]string) {
		t.Helper()
		w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s}
		var more bool
		synctest.Test(t, func(t *testing.T) {
			for range 2 {
				held, err := s.PendingRecipients()
				must(err)
				busy, err := w.anybody()
				must(err)
				more, err = w.standing(held, busy)
				must(err)
				time.Sleep(regular)
			}
		})
		if more != waits {
			t.Fatal(name, "waits", more)
		}
		for _, to := range []project.Session{coordinator, p.Manager} {
			held, err := s.Pending(to)
			must(err)
			got := ""
			for _, m := range held {
				got += m.Text
				must(s.Accept(to, []int64{m.ID}))
			}
			if got != want[to] {
				t.Fatalf("%s: %s was told %q, want %q", name, to.ID, got, want[to])
			}
		}
	}
	open, err := s.Open()
	must(err)
	first := map[project.Session]string{coordinator: standsStill(open, p.Workspace, false)}
	busy, err := lockJob(lockPath(dir, root), work.ErrOwned)
	must(err)
	look("an agent works", true, nil)
	must(busy.Close())
	must(s.Pause(p.Manager, true))
	look("a pause", false, nil)
	must(s.Pause(p.Manager, false))
	_, err = s.Tell(a.Target.Session, "a notice", "text")
	must(err)
	must(s.Undelivered(a.Target.Session, sessions.Unanswered))
	look("its model answers nobody", false, nil)
	must(s.Undelivered(a.Target.Session, "Claude cannot answer now: Usage limit reached")) // by an earlier build
	look("the same in the old words", false, nil)
	must(s.Undelivered(a.Target.Session, sessions.Gone))
	look("the coordinator", true, first)
	look("the manager", true, map[project.Session]string{p.Manager: standsStill(open, p.Workspace, true)})
	look("nobody", false, nil)
	answer, err := s.Send(coordinator, p.Manager.ID, 0, "It waits for you.")
	must(err)
	must(s.Accept(p.Manager, []int64{answer.ID}))
	look("an answer is no progress", false, nil)
	must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "another one"}, true))
	revision, err := s.ProductionOrder(a.Ticket)
	must(err)
	next, err := s.Take(a.Ticket, revision)
	must(err)
	a.Attempt = next.Attempt
	must(s.Attach(work.Target{Attempt: a.Attempt, Session: a.Target.Session, Root: root, Base: "base"}))
	look("the same list after progress", true, first)
	look("the same list after progress, the manager", true, map[project.Session]string{p.Manager: standsStill(open, p.Workspace, true)})
	_, err = s.Submit(work.Merge{Attempt: a.Attempt, Who: "worker", Revision: "commit"}) // It is no other matter.
	must(err)
	look("the same", false, nil)
	must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "not needed"}, false))
	if open, err = s.Open(); err != nil || len(open) == 0 {
		t.Fatal(open, err)
	}
	look("something else", true, map[project.Session]string{coordinator: standsStill(open, p.Workspace, false)})
	_, err = s.Tell(coordinator, "not taken", "not taken")
	must(err)
	must(s.Undelivered(coordinator, "conversation turn ended with status error"))
	look("the coordinator's turns fail", true, map[project.Session]string{coordinator: "not taken", p.Manager: standsStill(open, p.Workspace, true)})
}

// A start whose reason to fail is gone has to go on by itself, also if nothing
// else is under way, and tries that fail must not keep anybody from hearing that
// everything stands still. The test above gives the looks itself and starts nothing.
func TestAFailedStartIsTriedAgainWhileEverythingStandsStill(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\ntest \"$1\" = ticket || exit 0\necho >> \"$HOME/tries\"\ntest -e \"$HOME/repaired\"\n"), 0700))
	for _, c := range []struct {
		name     string
		repaired time.Duration
		want     string // who hears that everything stands still, and the end, each with its minute
	}{
		{"repaired after 90 seconds", 90 * time.Second, "coordinator 1, started 2, tries 3"},
		{"never repaired", time.Hour, "coordinator 1, manager 3, ended 3, tries 4"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			p, s, a, _ := planned(t, root)
			must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "another one"}, true)) // So it is due again.
			coordinator := project.Session{Home: root, ID: "coordinator"}
			inv, err := work.Inspect(p)
			must(err)
			launch, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
			must(err)
			must(s.AttachInitial(launch, coordinator))
			dir, err := p.Operations()
			must(err)
			repository(t, p.Workspace)
			commits, err := s.Commits()
			must(err)
			got, started := "", errors.New("started")
			synctest.Test(t, func(t *testing.T) { // The clock jumps, as above.
				began := time.Now()
				note := func(what string) { got += fmt.Sprintf("%s %d, ", what, time.Since(began)/time.Minute) }
				w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: p.Workspace}}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
				_, err := w.run(func() (int64, error) { // Meanwhile everybody takes what it is told.
					for _, to := range []project.Session{coordinator, p.Manager, a.Target.Session} {
						held, err := s.Pending(to)
						must(err)
						for _, m := range held {
							if strings.Contains(m.Text, "nothing can start by itself") {
								note(to.ID)
							}
							must(s.Accept(to, []int64{m.ID}))
						}
					}
					if time.Since(began) >= c.repaired {
						must(os.WriteFile(filepath.Join(root, "repaired"), nil, 0600))
					}
					if w.again {
						return 0, started
					}
					return commits()
				})
				if errors.Is(err, started) {
					note("started")
				} else {
					must(err)
					note("ended")
				}
			})
			tries, err := os.ReadFile(filepath.Join(root, "tries"))
			must(err)
			if got += fmt.Sprint("tries ", len(tries)); got != c.want {
				t.Fatalf("%s, want %s", got, c.want)
			}
		})
	}
}

// What the watcher only waits for must not keep anybody from hearing that
// everything stands still. A project with a daily test nearly always waits for
// it. The tests above have none of these, or no look of the watcher's own.
func TestStandstillIsToldWhateverTheWatcherWaitsFor(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2")
	t.Cleanup(func() { os.Remove(command) })
	for _, c := range []struct {
		name  string
		waits bool   // for a daily test that is not due, a start refused each minute and a change in line
		want  string // who hears it, and the end, each with its minute
	}{
		{"nothing besides", false, "coordinator 1, manager 3, ended 3"},
		// Nobody looks at the change for five minutes, as during a long merge.
		{"all it can wait for", true, "coordinator 6, manager 8, still there"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			t.Setenv("HOME", root)
			manager, coordinator := project.Session{Home: root, ID: "manager"}, project.Session{Home: root, ID: "coordinator"}
			p, err := project.Establish(manager, "test", filepath.Join(root, "project"))
			must(err)
			s, err := work.Open(p)
			must(err)
			defer s.Close()
			brief, err := p.Retain("assignment")
			must(err)
			_, err = s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
			must(err)
			inv, err := work.Inspect(p)
			must(err)
			launch, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
			must(err)
			must(s.AttachInitial(launch, coordinator))
			dir, err := p.Operations()
			must(err)
			repository(t, p.Workspace)
			if c.waits {
				must(os.WriteFile(filepath.Join(p.Workspace, "pipeline.json"), []byte(`{"fast":{"any":{"run":"true"}},"long":{"slow":{"run":"true","every":"24h"}}}`), 0600))
				for _, args := range [][]string{{"add", "pipeline.json"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "second"}} {
					must(exec.Command("git", append([]string{"-C", p.Workspace}, args...)...).Run())
				}
			}
			end := "1" // The start of the architect fails, or is refused.
			if c.waits {
				end = "0"
			}
			must(os.WriteFile(command, []byte("#!/bin/sh\nexit "+end+"\n"), 0700))
			commits, err := s.Commits()
			must(err)
			got, enough := "", errors.New("enough")
			synctest.Test(t, func(t *testing.T) { // The clock jumps, as above.
				began := time.Now()
				if c.waits {
					at := began.Format(time.RFC3339Nano)
					must(s.RecordTrial(work.Trial{Test: "slow", Version: "older", Began: at, Ended: at, Outcome: work.Pass, Folder: "f"}))
					_, err := s.Submit(work.Merge{Who: "worker", Revision: "commit"})
					must(err)
				}
				note := func(what string) { got += fmt.Sprintf("%s %d, ", what, time.Since(began)/time.Minute) }
				w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: p.Workspace}}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
				_, err := w.run(func() (int64, error) { // Meanwhile the change is looked at, and everybody takes what it is told.
					next, err := s.InLine()
					must(err)
					if time.Since(began) < 5*time.Minute {
						next = nil
					}
					for _, m := range next {
						must(s.EndTry(m, work.MergeAnswer{Outcome: work.StillWaits, Reason: "held", Commit: m.Revision}))
					}
					for _, to := range []project.Session{coordinator, manager} {
						held, err := s.Pending(to)
						must(err)
						for _, m := range held {
							note(to.ID)
							must(s.Accept(to, []int64{m.ID}))
						}
					}
					if time.Since(began) >= 10*time.Minute { // Two more than the last one that is told.
						return 0, enough
					}
					return commits()
				})
				if errors.Is(err, enough) {
					got += "still there"
				} else {
					must(err)
					note("ended")
				}
			})
			if got = strings.TrimSuffix(got, ", "); got != c.want {
				t.Fatalf("%s, want %s", got, c.want)
			}
		})
	}
}

// noDoor is what an implementer outside the sandbox has.
func noDoor(_ project.Session, err error) error { return err }

// A reviewer relies on the check it is given: that of another version proves
// nothing about this one, and a missing one is a fact to report, no reason to
// stop. The test in Merging asks only for a version, not who asks for which.
func TestReviewAndRecheckGetTheCheckOfTheirVersion(t *testing.T) {
	for name, want := range map[string][2]string{
		"checked": {`"MergeCheck":{"Run":"/merging/output/1","Outcome":"pass"}`, "/merging/output/2 pass"},
		"missing": {`"MergeCheck":{"Outcome":"missing"}`, " missing"},
	} {
		t.Run(name, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			p, s, a := working(t, root)
			repository(t, p.Workspace)
			repository(t, p.Workspace)
			r := Runner{Project: p, Bin: root, Main: merging.Merger{Workspace: p.Workspace, Authority: p.Workspace, Dir: "/merging"}, Settings: Settings{Home: root}} // It has no Freehand, so nothing starts.
			out, err := exec.Command("git", "-C", p.Workspace, "rev-list", "--reverse", "main").Output()
			must(err)
			versions := strings.Fields(string(out)) // the reviewed one and that of the fix
			land := func(a work.Attempt, version string) {
				m, err := s.Submit(work.Merge{Attempt: a, Who: "worker", Revision: "commit"})
				must(err)
				if name == "checked" {
					must(s.NoteJoined(*m, version))
				}
				must(s.RecordMerge(*m, work.MergeAnswer{Outcome: work.Merged, Commit: "commit", Main: version}, "base", "evidence"))
			}
			land(a.Attempt, versions[0])
			starts, err := s.FirstStarts()
			must(err)
			due := func(kind string) work.FirstStart {
				return starts[slices.IndexFunc(starts, func(f work.FirstStart) bool { return f.Kind == kind })]
			}
			job := due(work.CodeReview).Review
			problem := r.Job(job.Job)
			order, _ := exec.Command("sh", "-c", `cat "$HOME"/.local/share/gui2/projects/*/execution-*/order.txt`).Output()
			if !strings.Contains(string(order), want[0]) {
				t.Fatalf("the review got %q, want %s: %v", order, want[0], problem)
			}
			coordinator, reviewer := project.Session{Home: root, ID: "coordinator"}, project.Session{Home: root, ID: "reviewer"}
			reserved, err := s.ReserveInitial(due(work.Coordinator).Job, root)
			must(err)
			must(s.AttachInitial(reserved, coordinator))
			// The reviewer finds something, and its fix is the next version.
			call, err := s.PrepareReview(job, versions[:1])
			must(err)
			reserved, err = s.TakeReview(call, filepath.Join(root, "review"))
			must(err)
			must(s.AttachInitial(reserved, reviewer))
			report, err := s.RecordReview(reviewer, work.ReviewReport{ReviewJob: job, Findings: []work.Finding{{Condition: "c", Evidence: "e", Consequence: "q"}}})
			must(err)
			decided, err := s.DecideFinding(coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report.Revision, Number: 1}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"})
			must(err)
			fix, err := s.IssueFix(coordinator, work.FixRequest{Decision: decided.Revision, Ticket: "F", Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
			must(err)
			f, err := s.Take("F", fix.Revision)
			must(err)
			land(f.Attempt, versions[1])
			got, err := r.RecheckInput(s, reviewer, decided.Revision)
			must(err)
			if check := got.MergeCheck.Run + " " + got.MergeCheck.Outcome; got.IntegratedVersion != versions[1] || check != want[1] {
				t.Fatalf("the recheck got %+v, want %s", got, want[1])
			}
		})
	}
}
