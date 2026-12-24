package work_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// A design can change under a ticket that has started. Whatever changed, the
// manager must have a next step that is allowed, or the ticket holds its slot
// and the new plan forever.
func TestStartedTicketHasAWayOutWhenItsDesignChanges(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 3))
	record := func(plan work.ImplementationPlan) work.PlanReceipt {
		t.Helper()
		r, err := s.RecordPlan(planner, plan)
		must(err)
		return r
	}
	start := func(plan, ticket string, stages ...work.StageRef) work.Assignment {
		t.Helper()
		order, err := s.Detail(planner, work.TicketDetail{Ticket: ticket, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify", RequiresStages: stages})
		must(err)
		a, err := s.Take(ticket, order.Revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker-" + ticket}}))
		return a
	}
	planned := func(stage string, tickets ...string) (list []work.PlannedTicket) {
		for _, id := range tickets {
			list = append(list, work.PlannedTicket{Ticket: id, Stage: stage, Title: id, Description: "change " + id, Size: "small"})
		}
		return list
	}
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: planned("read", "done", "kept", "dropped")}
	one := record(reader)
	done := start(one.Revision, "done")
	_, err = s.Record(work.Submission{Attempt: done.Attempt, Revision: "done", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(done.Attempt)
	must(err)
	must(s.Observe(done.Attempt, work.Observation{Base: "base", QueueID: "queue", Combined: "main", Evidence: "check"}))
	kept, dropped := start(one.Revision, "kept"), start(one.Revision, "dropped")
	affected := func(want ...string) []work.Affected {
		t.Helper()
		list, err := s.Affected()
		must(err)
		var got []string
		for _, a := range list {
			got = append(got, a.Ticket)
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatal("affected", got, "want", want)
		}
		return list
	}
	affected()

	// The design is returned and replaced.
	returned, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: read.Release, Decision: "return", Reason: "line ends", Evidence: "CRLF"})
	must(err)
	if a := affected("dropped", "kept"); !strings.Contains(a[0].Change, "returned") {
		t.Fatal(a)
	}
	if err = s.MayRun(kept.Attempt); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	must(s.ReturnDesign(returned.Ref))
	raw, err := p.Revision(read.Output)
	must(err)
	var design work.FunctionalDesign
	must(json.Unmarshal([]byte(raw), &design))
	design.Design += " with line ends"
	owed, err := s.Owed()
	must(err)
	fixed, err := s.OfferFunctional(*owed[0].Session, design)
	must(err)
	released, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Decision: "release", Reason: "covered", Evidence: "checked"})
	must(err)
	next := work.PlanningRequest{Job: fixed.PlanningJob, Output: fixed.Output, Release: released.Ref}
	if err = s.AssignPlanning(next); !errors.Is(err, work.ErrOwned) {
		t.Fatal("planned over undecided work", err)
	}
	decide := func(ticket, decision string) error {
		return s.DecideStarted(p.Manager, work.StartedDecision{Ticket: ticket, Decision: decision, Reason: "compared both designs"})
	}
	if err = s.DecideStarted(planner, work.StartedDecision{Ticket: "kept", Decision: "keep", Reason: "mine"}); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	if err = decide("done", "withdraw"); err == nil {
		t.Fatal("withdrew finished work")
	}
	must(decide("kept", "keep"))
	must(s.MayRun(kept.Attempt))
	affected("dropped")
	must(decide("dropped", "withdraw"))
	affected()
	if err = s.MayRun(dropped.Attempt); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("withdrawn work may run", err)
	}
	if _, err = s.Record(work.Submission{Attempt: dropped.Attempt, Revision: "late", Run: "run"}, "notes"); !errors.Is(err, work.ErrAttempt) {
		t.Fatal("withdrawn work submitted", err)
	}
	unfinished, err := s.Unfinished()
	must(err)
	if len(unfinished) != 1 || unfinished[0].Ticket != "kept" {
		t.Fatal(unfinished)
	}
	must(s.AssignPlanning(next))
	// Work ordered for the old design cannot fill the new one. A plan that uses
	// its name again would wait for it forever.
	for _, old := range []string{"done", "kept", "dropped"} {
		reused := work.ImplementationPlan{PlanningRequest: next, Sequence: "again", Verification: "show", Tickets: planned("read", "again", old)}
		if _, err = s.RecordPlan(planner, reused); err == nil || !strings.Contains(err.Error(), old) {
			t.Fatal("reused", old, err)
		}
	}
	replaced := work.ImplementationPlan{PlanningRequest: next, Sequence: "again", Verification: "show", Tickets: planned("read", "again")}
	two := record(replaced)
	again := start(two.Revision, "again") // The withdrawn ticket gave its slot back.

	// Another design depends on this one. Releasing it again must not strand
	// the ticket that was built on it.
	_, err = s.Record(work.Submission{Attempt: again.Attempt, Revision: "again", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(again.Attempt)
	must(err)
	must(s.Observe(again.Attempt, work.Observation{Base: "main", QueueID: "next", Combined: "tip", Evidence: "check"}))
	coordinator := project.Session{Home: p.Manager.Home, ID: "coordinator"}
	role, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(role, coordinator))
	stage := work.StageRef{Stage: "read", Revision: fixed.Output}
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: stage, IntegratedVersion: "tip", Evidence: "shown"}, work.Coverage{Version: "tip", Publications: map[string]string{"again": "tip"}})
	must(err)
	must(s.AssignPlanning(edit))
	editor := record(work.ImplementationPlan{PlanningRequest: edit, Sequence: "edit", Verification: "edit", Tickets: planned("edit", "dependent")})
	dependent := start(editor.Revision, "dependent", stage)
	hold, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Previous: released.Ref, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	free, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Previous: hold.Ref, Decision: "release", Reason: "answered", Evidence: "same"})
	must(err)
	if a := affected("dependent"); !strings.Contains(a[0].Change, "released again") {
		t.Fatal(a)
	}
	must(decide("dependent", "keep"))
	must(s.MayRun(dependent.Attempt))
	affected()

	// Finished, it rests only on its own design. Whether the stage it was built
	// on still counts is a question for the assessment, and it has an answer.
	_, err = s.Record(work.Submission{Attempt: dependent.Attempt, Revision: "dependent", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(dependent.Attempt)
	must(err)
	must(s.Observe(dependent.Attempt, work.Observation{Base: "tip", QueueID: "last", Combined: "top", Evidence: "check"}))
	hold, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Previous: free.Ref, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	free, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: fixed.Output, Assignment: fixed.PlanningJob, Previous: hold.Ref, Decision: "release", Reason: "answered", Evidence: "same"})
	must(err)
	replaced.Release, replaced.Previous = free.Ref, two.Revision
	must(s.AssignPlanning(replaced.PlanningRequest))
	three := record(replaced)
	_, err = s.ConfirmImpact(p.Manager, work.ImpactReview{Plan: three.Revision, Previous: released.Ref, Evidence: "unchanged", Prerequisites: map[string]string{"read": "tip"}})
	must(err)
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "edit", Revision: edit.Output}, IntegratedVersion: "top", Evidence: "shown"},
		work.Coverage{Version: "top", Publications: map[string]string{"dependent": "top"}, Prerequisites: []work.StageVersion{{StageRef: stage, IntegratedVersion: "tip"}}})
	must(err)
}

// A withdrawn ticket will never land. The stage it belonged to must still be
// possible to finish and accept, with other work in its place.
func TestWithdrawnTicketLeavesItsStage(t *testing.T) {
	t.Run("beside finished work", func(t *testing.T) { checkWithdrawnTicket(t, false) })
	t.Run("alone", func(t *testing.T) { checkWithdrawnTicket(t, true) })
}

func checkWithdrawnTicket(t *testing.T, alone bool) {
	p, s, read, _ := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 2))
	coordinator := project.Session{Home: p.Manager.Home, ID: "coordinator"}
	role, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(role, coordinator))
	ticket := func(id string) work.PlannedTicket {
		return work.PlannedTicket{Ticket: id, Stage: "read", Title: id, Description: "change " + id, Size: "small"}
	}
	start := func(plan, id string) (work.Attempt, string) {
		t.Helper()
		order, err := s.Detail(planner, work.TicketDetail{Ticket: id, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
		must(err)
		a, err := s.Take(id, order.Revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker-" + id}}))
		return a.Attempt, order.Revision
	}
	land := func(a work.Attempt, version string) {
		t.Helper()
		_, err := s.Record(work.Submission{Attempt: a, Revision: "commit-" + a.Ticket, Run: "run"}, "notes")
		must(err)
		_, _, err = s.BeginLanding(a)
		must(err)
		must(s.Observe(a, work.Observation{Base: "base", QueueID: "queue-" + a.Ticket, Combined: version, Evidence: "check"}))
	}
	plan := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: []work.PlannedTicket{ticket("wrong")}}
	if !alone {
		plan.Tickets = append(plan.Tickets, ticket("good"))
	}
	one, err := s.RecordPlan(planner, plan)
	must(err)
	orders, publications := map[string]string{}, map[string]string{"right": "two"}
	if !alone {
		var good work.Attempt
		good, orders["good"] = start(one.Revision, "good")
		land(good, "one")
		publications["good"] = "one"
	}
	start(one.Revision, "wrong")

	hold, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: read.Release, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	must(s.DecideStarted(p.Manager, work.StartedDecision{Ticket: "wrong", Decision: "withdraw", Reason: "the wrong way"}))
	again, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "answered", Evidence: "same"})
	must(err)
	plan.Release, plan.Previous = again.Ref, one.Revision
	must(s.AssignPlanning(plan.PlanningRequest))
	if _, err = s.RecordPlan(planner, plan); err == nil || !strings.Contains(err.Error(), "wrong was withdrawn") {
		t.Fatal("planned withdrawn work", err)
	}
	plan.Tickets[0] = ticket("right")
	two, err := s.RecordPlan(planner, plan)
	must(err)
	// What stays on main needs the manager's word for the new release first, and
	// that is a wait, not a fault. Withdrawn work needs nobody's word.
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "right", Plans: []string{two.Revision}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	must(err)
	ready := func(want int) {
		t.Helper()
		if got, err := s.Ready(nil); err != nil || len(got.Ready) != want || len(got.Stale) != 0 {
			t.Fatal(got, err)
		}
	}
	confirm := func(plan, previous string) {
		t.Helper()
		if !alone || orders["right"] != "" {
			_, err = s.ConfirmImpact(p.Manager, work.ImpactReview{Plan: plan, Previous: previous, Evidence: "unchanged", Orders: orders})
			must(err)
		}
	}
	if rest := judged(t, s, work.Confirm); (len(rest) == 0) != alone || !alone && rest[0].Subject != "ticket good" {
		t.Fatal(rest)
	}
	if !alone {
		ready(0)
		waitsForConfirmation(t, p, "read")
	}
	confirm(two.Revision, read.Release)
	ready(1)
	a, err := s.Take("right", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker-right"}}))
	right := a.Attempt
	orders["right"] = order.Revision
	land(right, "two")
	ripe := judged(t, s, work.Assessable)
	if len(ripe) != 1 || ripe[0].Version != "two" {
		t.Fatal(ripe)
	}
	// Released and confirmed once more, nothing on main has changed, but the
	// stage can be judged again and the coordinator has to hear of it.
	hold, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: again.Ref, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	if held := judged(t, s, work.Assessable); len(held) != 0 {
		t.Fatal("a held design to judge", held)
	}
	last, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: hold.Ref, Decision: "release", Reason: "answered", Evidence: "same"})
	must(err)
	plan.Release, plan.Previous = last.Ref, two.Revision
	must(s.AssignPlanning(plan.PlanningRequest))
	three, err := s.RecordPlan(planner, plan)
	must(err)
	confirm(three.Revision, again.Ref)
	if next := judged(t, s, work.Assessable); len(next) != 1 || next[0].Version != "two" || next[0].Fact == ripe[0].Fact {
		t.Fatal(next)
	}
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: read.Output}, IntegratedVersion: "two", Evidence: "shown"},
		work.Coverage{Version: "two", Publications: publications})
	must(err)
}

// An order can wait for a stage of another design. Only the manager can say
// whether that stage still counts after a new release, and only the planner can
// turn to its replacement. Asking the wrong one goes on forever, because every
// new order looks like an answer.
func TestOrderWaitsForWhoeverCanSettleIt(t *testing.T) {
	t.Run("finished", func(t *testing.T) { checkDependentOrder(t, false) })
	t.Run("withdrawn", func(t *testing.T) { checkDependentOrder(t, true) })
}

func checkDependentOrder(t *testing.T, withdraw bool) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner, coordinator := project.Session{Home: p.Manager.Home, ID: "planner"}, project.Session{Home: p.Manager.Home, ID: "coordinator"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 2))
	role, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(role, coordinator))
	record := func(plan work.ImplementationPlan) string {
		t.Helper()
		r, err := s.RecordPlan(planner, plan)
		must(err)
		return r.Revision
	}
	order := func(plan, id string, stages ...work.StageRef) string {
		t.Helper()
		r, err := s.Detail(planner, work.TicketDetail{Ticket: id, Plans: []string{plan}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify", RequiresStages: stages})
		must(err)
		return r.Revision
	}
	start := func(id, revision string) work.Attempt {
		t.Helper()
		a, err := s.Take(id, revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker-" + id}}))
		return a.Attempt
	}
	land := func(a work.Attempt, version string) {
		t.Helper()
		_, err := s.Record(work.Submission{Attempt: a, Revision: "commit-" + a.Ticket, Run: "run"}, "notes")
		must(err)
		_, _, err = s.BeginLanding(a)
		must(err)
		must(s.Observe(a, work.Observation{Base: "base", QueueID: "queue-" + a.Ticket, Combined: version, Evidence: "check"}))
	}
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read", Size: "small"}}}
	reader.Previous = record(reader)
	land(start("T", order(reader.Previous, "T")), "one")
	stage := work.StageRef{Stage: "read", Revision: read.Output}
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: stage, IntegratedVersion: "one", Evidence: "shown"}, work.Coverage{Version: "one", Publications: map[string]string{"T": "one"}})
	must(err)
	must(s.AssignPlanning(edit))
	editor := record(work.ImplementationPlan{PlanningRequest: edit, Sequence: "edit", Verification: "edit", Tickets: []work.PlannedTicket{{Ticket: "U", Stage: "edit", Title: "Edit", Description: "Edit", Size: "small"}}})
	dependent := order(editor, "U", stage)
	supply := func(ready, stale int) {
		t.Helper()
		got, err := s.Ready(nil)
		must(err)
		if len(got.Ready) != ready || len(got.Stale) != stale {
			t.Fatal("ready", got.Ready, "stale", got.Stale)
		}
		d, err := s.Demand(got, 4)
		must(err)
		if (d != nil) != (stale != 0) {
			t.Fatal("asked for", d)
		}
	}
	review := func(previous, decision string) string {
		t.Helper()
		r, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: read.Output, Assignment: read.Job, Previous: previous, Decision: decision, Reason: "after " + previous, Evidence: "checked"})
		must(err)
		return r.Ref
	}
	releaseAgain := func(previous string) string {
		t.Helper()
		reader.Release = review(review(previous, "hold"), "release")
		must(s.AssignPlanning(reader.PlanningRequest))
		reader.Previous = record(reader)
		return reader.Release
	}
	confirm := func() {
		t.Helper()
		_, err := s.ConfirmImpact(p.Manager, work.ImpactReview{Plan: reader.Previous, Previous: read.Release, Evidence: "unchanged", Prerequisites: map[string]string{"read": "one"}})
		must(err)
	}
	supply(1, 0)
	current := releaseAgain(read.Release)
	supply(0, 0) // the manager's
	waitsForConfirmation(t, p, "read")
	decisions(t, p, "manager: confirm read")
	confirm()
	decisions(t, p)
	supply(1, 0)
	current = review(current, "return")
	supply(0, 1) // the planner's
	current = releaseAgain(current)
	confirm()
	supply(1, 0)

	u := start("U", dependent)
	if withdraw {
		// The plan of its own design has not changed, but it needs new work.
		releaseAgain(current)
		must(s.Exhausted(planner, "everything is ordered"))
		supply(0, 0)
		must(s.DecideStarted(p.Manager, work.StartedDecision{Ticket: "U", Decision: "withdraw", Reason: "the wrong way"}))
		d, err := s.Demand(work.Supply{}, 4)
		must(err)
		if d == nil || len(d.Unordered) != 1 || d.Unordered[0] != "U" {
			t.Fatal("nobody asked for a replacement", d)
		}
		return
	}
	land(u, "two")
	ripe := judged(t, s, work.Assessable)
	if len(ripe) != 1 || ripe[0].Subject != "edit" {
		t.Fatal(ripe)
	}
	releaseAgain(current)
	if held := judged(t, s, work.Assessable); len(held) != 0 {
		t.Fatal("judged on an unconfirmed prerequisite", held)
	}
	confirm()
	if next := judged(t, s, work.Assessable); len(next) != 1 || next[0].Fact == ripe[0].Fact {
		t.Fatal("not told that it can be judged again", next)
	}
}

// One ticket can serve stages of two designs. Finished, it must not keep one
// stage waiting for a change in the design of the other.
func TestSharedTicketCountsForEachDesignAlone(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner, coordinator := project.Session{Home: p.Manager.Home, ID: "planner"}, project.Session{Home: p.Manager.Home, ID: "coordinator"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	inv, err := work.Inspect(p)
	must(err)
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	role, err := s.ReserveInitial(*inv.Entry, inv.Entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(role, coordinator))
	one, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Verification: "show", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Both", Description: "Read and edit", Size: "small"}}})
	must(err)
	must(s.AssignPlanning(edit))
	two, err := s.RecordPlan(planner, work.ImplementationPlan{PlanningRequest: edit, Sequence: "with T", Verification: "edit", Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: one.Revision}}})
	must(err)
	order, err := s.Detail(planner, work.TicketDetail{Ticket: "T", Plans: []string{one.Revision, two.Revision}, Goal: "test", Boundaries: "fixture", Sources: "notes", Verification: "verify"})
	must(err)
	a, err := s.Take("T", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker"}}))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "commit", Run: "run"}, "notes")
	must(err)
	_, _, err = s.BeginLanding(a.Attempt)
	must(err)
	must(s.Observe(a.Attempt, work.Observation{Base: "base", QueueID: "queue", Combined: "main", Evidence: "check"}))
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "return", Reason: "edit differently", Evidence: "new case"})
	must(err)
	if told := judged(t, s, work.Assessable); len(told) != 1 || told[0].Subject != "read" {
		t.Fatal(told)
	}
	_, err = s.Assess(coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: "read", Revision: read.Output}, IntegratedVersion: "main", Evidence: "shown"}, work.Coverage{Version: "main", Publications: map[string]string{"T": "main"}})
	must(err)
}
