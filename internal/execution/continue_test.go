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

// A worker that submits and ends its turn during a look has not stopped early, and
// must not be told so because the look had read its ticket before.
func TestFinishedWorkerIsNotIdle(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, read := working(t, root)
	dir, err := p.Operations()
	must(err)
	lock, err := lockJob(lockPath(dir, root), work.ErrOwned)
	must(err)
	check := func(want bool) {
		t.Helper()
		if got, err := idle(s, dir, read); err != nil || got != want {
			t.Fatal("idle", got, "want", want, err)
		}
	}
	check(false)
	must(lock.Close())
	check(true)
	// It is not reminded while it waits for an answer, which would only cost it a turn.
	question, err := s.Send(read.Target.Session, p.Manager.ID, 0, "which one?")
	must(err)
	_, err = s.Wait(*read.Target)
	must(err)
	check(false)
	answer, err := s.Send(p.Manager, "", question.ID, "this one")
	must(err)
	must(s.Accept(read.Target.Session, []int64{answer.ID}))
	check(true)
	// Nor is it reminded while its change waits for main.
	change, err := s.Submit(work.Merge{Attempt: read.Attempt, Who: "worker", Revision: "commit"})
	must(err)
	check(false)
	must(s.NoteJoined(*change, "main"))
	must(s.RecordMerge(*change, work.MergeAnswer{Outcome: work.Merged, Commit: "commit", Main: "main"}, "base", "evidence"))
	check(false)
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

// In a quiet project nothing else brings the watcher back to a refused start,
// and nobody is told of one. A failed start is told and must not keep the
// watcher: each try can leave a checkout.
func TestRefusedStartIsTriedAgainInAQuietProject(t *testing.T) {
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
	_, err = s.Begin(manager, work.Production{AssignmentRevision: brief, VerificationRef: "fixture", AuthorizationRef: "fixture"})
	must(err)
	dir, err := p.Operations()
	must(err)
	// A claim that comes too late is a refusal, and ends its process in order.
	must(Runner{Project: p}.Job("no longer due"))

	repository(t, p.Workspace)
	// The watcher runs the gui2 beside its own program. This one starts nothing.
	self, err := os.Executable()
	must(err)
	command, calls := filepath.Join(filepath.Dir(self), "gui2"), filepath.Join(root, "calls")
	t.Cleanup(func() { os.Remove(command) })
	commits, err := s.Commits()
	must(err)
	for _, c := range []struct {
		name, script string
		starts       int // of the architect and the coordinator
	}{
		{"refused, then failed", `grep -q "$3" "$HOME/calls"; again=$?; echo "$3" >> "$HOME/calls"; test $again != 0`, 4}, // the failed ones again at the second look
		{"failed", `echo "$3" >> "$HOME/calls"; exit 1`, 2},
	} {
		must(os.WriteFile(command, []byte("#!/bin/sh\n"+c.script+"\n"), 0700))
		must(os.WriteFile(calls, nil, 0600))
		// In this bubble the clock jumps ahead whenever everybody only waits for
		// a time. While a gui2 it started runs, it stands still.
		synctest.Test(t, func(t *testing.T) {
			w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: p.Workspace}}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
			done := make(chan error, 1)
			go func() {
				_, err := w.run(commits)
				done <- err
			}()
			for range int(5 * regular / cadence) {
				select {
				case err := <-done:
					must(err)
					return
				case <-time.After(cadence): // The manager takes what it is told.
					held, err := s.Pending(manager)
					must(err)
					for _, m := range held {
						must(s.Accept(manager, []int64{m.ID}))
					}
				}
			}
			t.Fatal(c.name, "still watching")
		})
		data, err := os.ReadFile(calls)
		must(err)
		if n := strings.Count(string(data), "\n"); n != c.starts {
			t.Fatal(c.name, "starts", n, "want", c.starts)
		}
	}
}

// An implementer who finishes its turn during a pause still runs checks, and
// without workers they are slow. A ticket stays open for the whole pause, so
// workers for it, or a watcher, would wait for nothing.
func TestPauseKeepsWorkersOnlyForWhoHasATurn(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, _ := working(t, root)
	dir, err := p.Operations()
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Workers":["any"]}`), 0600))
	calls := filepath.Join(root, "calls")
	must(os.WriteFile(calls, nil, 0600))
	must(os.Mkdir(filepath.Join(root, "bin"), 0700))
	must(os.WriteFile(filepath.Join(root, "bin", "offload"), []byte("#!/bin/sh\necho asked >> '"+calls+"'\n"), 0700))
	t.Setenv("PATH", filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	must(s.Pause(p.Manager, true))
	commits, err := s.Commits()
	must(err)
	watch := func(turn time.Duration, want int) {
		t.Helper()
		must(os.WriteFile(calls, nil, 0600))
		synctest.Test(t, func(t *testing.T) { // The clock jumps, as above.
			if turn > 0 {
				lock, err := lockJob(lockPath(dir, root), work.ErrOwned)
				must(err)
				time.AfterFunc(turn, func() { lock.Close() })
			}
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended)}
			began := time.Now()
			_, err := w.run(commits)
			must(err)
			if took := time.Since(began); took < turn || took > turn+regular {
				t.Fatal("watched for", took, "with a turn of", turn)
			}
		})
		data, err := os.ReadFile(calls)
		must(err)
		if n := strings.Count(string(data), "\n"); n != want {
			t.Fatal("asked for a worker", n, "times, want", want, "with a turn of", turn)
		}
	}
	watch(2*regular+regular/2, 3) // Each worker ends at once here, so every regular look asks again.
	watch(0, 0)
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

// An agent can outlive its runner. At work it must not hear that it stopped, and
// afterwards only what is true. The other tests of a stop have no process that
// still has the conversation.
func TestAgentThatOutlivesItsRunnerHasNotStopped(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for status, want := range map[string]string{"running": cutOff(nil), "done": ""} {
		t.Run(status, func(t *testing.T) {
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
			must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"`+status+`"}`), 0600))
			must(os.WriteFile(lockPath(dir, root), nil, 0600))
			must(remember(dir, lockPath(dir, root), "implementer", false, sessions.Headless{Home: root, Directory: root}, worker))
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
			look := func(want ...string) {
				t.Helper()
				// Between two regular looks there are others, without resumeCut.
				must(w.attendTicket(a))
				for range 2 {
					must(w.resumeCut())
					must(w.attendTicket(a))
				}
				held, err := s.Pending(worker)
				must(err)
				var got []string
				for _, m := range held {
					got = append(got, m.Text)
				}
				up, err := s.Pending(p.Manager) // There is no coordinator.
				must(err)
				if !slices.Equal(got, want) || len(up) != 0 {
					t.Fatalf("told %q, want %q; the coordinator %v", got, want, up)
				}
			}
			if want == "" {
				want = reminder(a.Attempt)
			}
			process, err := lockJob(filepath.Join(state, "session.lock"), work.ErrOwned)
			must(err)
			look()
			// A message meanwhile is no reason to call it unreachable: the process can still take it.
			m, err := s.Send(p.Manager, worker.ID, 0, "news")
			must(err)
			must(Settings{}.Record(p))
			must(Receive(p, worker.ID))
			held, err := s.Pending(worker)
			must(err)
			if len(held) != 1 || held[0].Problem != "" {
				t.Fatal("refused while its process has the conversation", held)
			}
			must(s.Accept(worker, []int64{m.ID}))
			must(process.Close())
			look(want)
		})
	}
}

// The page and the look during a pause must not call a ticket or a review left
// alone whose agent outlived its runner, and a reviewer must not be reminded
// then. The test above has only the reminder of an implementer.
func TestAgentThatOutlivesItsRunnerIsAtWork(t *testing.T) {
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
	job, err := s.RequestCode(p.Manager, work.CodeRequest{Key: "look", Assignment: "look", StageVersion: work.StageVersion{
		StageRef: work.StageRef{Stage: "read", Revision: inv.ReleasedPlanning[0].Output}, IntegratedVersion: "main"}}, []string{"main"})
	must(err)
	call, err := s.PrepareReview(job, []string{"main"})
	must(err)
	launch, err := s.TakeReview(call, t.TempDir())
	must(err)
	reviewer := project.Session{Home: root, ID: "reviewer"}
	must(s.AttachInitial(launch, reviewer))

	here, err := Present(p)
	must(err)
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
	ticket := func() (bool, error) {
		return here.Ticket(work.TicketProgress{Attempt: a.Attempt, Target: a.Target})
	}
	role := func() (bool, error) {
		agents, err := s.Agents()
		must(err)
		return here.Role(agents[slices.IndexFunc(agents, func(a work.Agent) bool { return a.Job == job.Job })])
	}
	review := func() error {
		owed, err := s.Owed()
		must(err)
		return w.attendRole(owed[slices.IndexFunc(owed, func(o work.Owed) bool { return o.Job == job.Job })])
	}
	for _, c := range []struct {
		agent  project.Session
		busy   func() (bool, error)
		attend func() error
		paused bool // whether a pause waits for its turn
	}{
		{a.Target.Session, ticket, func() error { return w.attendTicket(a) }, true},
		{reviewer, role, review, false},
	} {
		state := filepath.Join(root, "sessions", c.agent.ID, ".state")
		must(os.MkdirAll(state, 0700))
		must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"done"}`), 0600))
		process, err := lockJob(filepath.Join(state, "session.lock"), work.ErrOwned)
		must(err)
		check := func(want bool, reminders int) {
			t.Helper()
			if busy, err := c.busy(); err != nil || busy != want {
				t.Fatal(c.agent.ID, "at work", busy, "want", want, err)
			}
			must(s.Pause(p.Manager, true))
			if open, err := w.look(); err != nil || open != (want && c.paused) {
				t.Fatal(c.agent.ID, "the pause waits", open, err)
			}
			must(s.Pause(p.Manager, false))
			must(c.attend())
			if held, err := s.Pending(c.agent); err != nil || len(held) != reminders {
				t.Fatal(c.agent.ID, "was told", held, "want", reminders, err)
			}
		}
		check(true, 0)
		must(process.Close())
		check(false, 1)
	}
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
		synctest.Test(t, func(t *testing.T) { // The clock jumps, as above.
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
// second agent for the same job would then do the work twice. In the other
// tests of an agent that outlives its runner its conversation is known.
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
	const told = "coordinator 1, manager 3, "
	const later = "coordinator 6, manager 8, " // Nobody looks at the change for five minutes, as during a long merge.
	for _, c := range []struct {
		name                  string
		daily, refused, waits bool
		want                  string // who hears it, and the end, each with its minute
	}{
		{"nothing besides", false, false, false, told + "ended 3"},
		{"a daily test that is not due", true, false, false, told + "still there"},
		{"a start refused each minute", false, true, false, told + "still there"},
		{"a change that waits in line", false, false, true, later + "still there"},
		{"all three", true, true, true, later + "still there"},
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
			if c.daily {
				must(os.WriteFile(filepath.Join(p.Workspace, "pipeline.json"), []byte(`{"fast":{"any":{"run":"true"}},"long":{"slow":{"run":"true","every":"24h"}}}`), 0600))
				for _, args := range [][]string{{"add", "pipeline.json"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "second"}} {
					must(exec.Command("git", append([]string{"-C", p.Workspace}, args...)...).Run())
				}
			}
			end := "1" // The start of the architect fails, or is refused.
			if c.refused {
				end = "0"
			}
			must(os.WriteFile(command, []byte("#!/bin/sh\nexit "+end+"\n"), 0700))
			commits, err := s.Commits()
			must(err)
			got, enough := "", errors.New("enough")
			synctest.Test(t, func(t *testing.T) { // The clock jumps, as above.
				began := time.Now()
				if c.daily {
					at := began.Format(time.RFC3339Nano)
					must(s.RecordTrial(work.Trial{Test: "slow", Version: "older", Began: at, Ended: at, Outcome: work.Pass, Folder: "f"}))
				}
				if c.waits {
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

// Protects: a planner in the middle of a turn is not asked for orders, but
// keeps its share, and the others are asked all the same. Otherwise one that
// works for hours keeps the others idle, or they write its orders too.
func TestAPlannerAtWorkIsNotAskedAndKeepsItsShare(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	o := worktest.Offer(t, p, s, work.FunctionalStage{Stage: "a", Criteria: "a"})
	designs := []work.PlanningRequest{worktest.Released(t, p, s, o.Output), o.Another(t, p, s, "b", work.FunctionalStage{Stage: "b", Criteria: "b"})}
	jobs := []string{work.Planner, "planner-b"}
	for i, design := range designs {
		worktest.Plan(t, p, s, jobs[i], design)
	}
	for i, ticket := range []string{"A", "B"} {
		_, err = s.RecordPlan(project.Session{Home: root, ID: jobs[i]}, work.ImplementationPlan{PlanningRequest: designs[i], Sequence: "any", Verification: "show",
			Tickets: []work.PlannedTicket{{Ticket: ticket, Stage: strings.ToLower(ticket), Title: ticket, Description: ticket, Size: "small"}}})
		must(err)
	}
	must(s.SetAllowance(p.Manager, "fixture", 5))
	dir, err := p.Operations()
	must(err)
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s}
	asks := func(job, want string) {
		t.Helper()
		got, err := s.Pending(project.Session{Home: root, ID: job})
		must(err)
		if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || !strings.HasPrefix(got[0].Text, want)) {
			t.Fatalf("%s was asked %v, want %q", job, got, want)
		}
	}
	ready, err := s.Ready(nil)
	must(err)
	replenish := func() {
		t.Helper()
		busy, err := w.plannersAtWork()
		must(err)
		must(w.replenish(ready, busy))
	}
	turn, err := lockJob(initialLock(dir, work.Planner), work.ErrOwned)
	must(err)
	replenish()
	asks(work.Planner, "")
	asks("planner-b", "3 more orders are wanted from you. 0 are ready, for 5 slots. Planned tickets without a current order: B.")
	turn.Close()
	replenish()
	asks(work.Planner, "3 more orders are wanted from you. 0 are ready, for 5 slots. Planned tickets without a current order: A.")
	asks("planner-b", "3 more")
}

// Protects: planners work side by side, each on its own design. One that stops
// without its plan is reminded of that design, and the others hear nothing. A
// start that was lost is made again with the same design, also while the others
// are at work; otherwise its design is never planned, or planned by two.
func TestEachPlannerIsStartedAndRemindedForItsDesign(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	must(os.MkdirAll(filepath.Join(root, "project"), 0700))
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	o := worktest.Offer(t, p, s, work.FunctionalStage{Stage: "a", Criteria: "a"})
	designs := []work.PlanningRequest{worktest.Released(t, p, s, o.Output)}
	for _, id := range []string{"b", "c"} {
		designs = append(designs, o.Another(t, p, s, id, work.FunctionalStage{Stage: id, Criteria: id}))
	}
	coordinator := func() string {
		inv, err := work.Inspect(p)
		must(err)
		return inv.Entry.CoordinatorJob
	}()
	// planners are the starts that are due, by design.
	planners := func() map[string]string {
		t.Helper()
		due, err := s.FirstStarts()
		must(err)
		jobs := map[string]string{}
		for _, f := range due {
			if f.Kind == work.Planning {
				jobs[f.Planning.Output] = f.Job
			}
		}
		return jobs
	}
	jobs := planners()
	a, b, c := jobs[designs[0].Output], jobs[designs[1].Output], jobs[designs[2].Output]
	if len(jobs) != 3 || a != work.Planner || !strings.HasPrefix(b, "planner-") || !strings.HasPrefix(c, "planner-") || b == c {
		t.Fatal(jobs)
	}
	starts := oneLook(t, p, s)
	starts("job "+coordinator, "job "+a, "job "+b, "job "+c)

	// The Mac stops when nothing is known of the conversations of a and c.
	worktest.Plan(t, p, s, b, designs[1])
	for i, job := range map[int]string{0: a, 2: c} {
		_, err = s.TakeFirstPlanning(job, designs[i], t.TempDir())
		must(err)
	}
	starts("job "+coordinator, "job "+a, "job "+c)
	if again := planners(); len(again) != 2 || again[designs[0].Output] != a || again[designs[2].Output] != c {
		t.Fatal("not the same designs", again)
	}

	// The start of a goes through, and it is at work. b has stopped.
	worktest.Plan(t, p, s, a, designs[0])
	dir, err := p.Operations()
	must(err)
	turn, err := lockJob(initialLock(dir, a), work.ErrOwned)
	must(err)
	defer turn.Close()
	starts("job "+coordinator, "job "+c)
	hears := func(job string, want int) []work.Message {
		t.Helper()
		got, err := s.Pending(project.Session{Home: root, ID: job})
		must(err)
		if len(got) != want {
			t.Fatalf("%s heard %v", job, got)
		}
		return got
	}
	hears(a, 0)
	if text := hears(b, 1)[0].Text; !strings.Contains(text, "the plan for design "+designs[1].Output) || strings.Contains(text, designs[0].Output) || strings.Contains(text, designs[2].Output) {
		t.Fatal(text)
	}
}

// noDoor is what an implementer outside the sandbox has.
func noDoor(_ project.Session, err error) error { return err }

// Protects: a folder that has to stay does not hold up the watcher at every
// look, and still goes after another turn of its agent, or once main has its change.
func TestFolderThatStaysIsLookedAtOnce(t *testing.T) {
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
	worktest.Land(t, s, a.Attempt, "main")
	starts, err := s.Assign()
	must(err)
	job := starts[slices.IndexFunc(starts, func(f work.FirstStart) bool { return f.Review.Kind == work.CodeReview })].Review
	call, err := s.PrepareReview(job, []string{"main"})
	must(err)
	reserved, err := s.TakeReview(call, filepath.Join(root, "review"))
	must(err)
	reviewer := project.Session{Home: root, ID: "reviewer"}
	must(s.AttachInitial(reserved, reviewer))
	_, err = s.RecordReview(reviewer, work.ReviewReport{ReviewJob: job, Evidence: "looked"})
	must(err)
	state := filepath.Join(root, "sessions", "worker", ".state")
	must(os.MkdirAll(state, 0700))
	turn := func(at int64) {
		t.Helper()
		must(os.WriteFile(filepath.Join(state, "meta.json"), []byte(`{"status":"done"}`), 0600))
		must(os.Chtimes(filepath.Join(state, "meta.json"), time.Unix(at, 0), time.Unix(at, 0)))
	}
	w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, stayed: map[work.Done]time.Time{}}
	looks, stays := 0, false
	look := func(want int) {
		t.Helper()
		looks = 0
		for range 3 {
			must(w.tidy(func(_ project.Project, folder, _ string) (bool, error) {
				if folder != root {
					t.Error("looked at", folder)
				}
				looks++
				return stays, nil
			}))
		}
		if looks != want {
			t.Errorf("%d looks, want %d", looks, want)
		}
	}
	turn(1)
	look(3) // It waits for main, or is an ordinary worktree.
	stays = true
	look(1)
	look(0)
	turn(2)
	look(1)
	turn(3)
	stays = false
	look(3)
}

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

// The architect and the designer of the fixture have ended, its planner is at work and the coordinator's start is uncertain.
func TestInspectListsOnlyStartsThatMatter(t *testing.T) {
	p, s, a := working(t, t.TempDir())
	inv, err := work.Inspect(p)
	uncertain, reserved := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
	dir, opened := p.Operations()
	lock, locked := lockJob(initialLock(dir, work.Planner), work.ErrOwned)
	defer lock.Close()
	out, inspected := Inspect(p)
	if err = errors.Join(err, reserved, opened, locked, inspected); err != nil || len(inv.Launches) != 3 || len(out.Initial) != 2 || out.Initial[0].Job != work.Planner || !out.Initial[0].OwnerLive || out.Initial[1].Job != uncertain.Job || len(out.Attempts) != 1 || out.Attempts[0].Attempt != a.Attempt {
		t.Fatalf("%+v %+v %v", inv.Launches, out, err)
	}
}
