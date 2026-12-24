package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func TestCoordinatorChecksAllPlannedWork(t *testing.T) { checkAssessment(t, false) }
func TestEarlyReviewCorrection(t *testing.T)           { checkAssessment(t, true) }

func checkAssessment(t *testing.T, earlyReview bool) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	actor := project.Session{Home: p.Manager.Home, ID: "coordinator"}
	inv, err := work.Inspect(p)
	must(err)
	entry := *inv.Entry
	start, err := s.ReserveInitial(entry.CoordinatorJob, t.TempDir())
	must(err)
	must(s.AttachInitial(start, actor))
	must(s.SetAllowance(p.Manager, "fixture allowance", 1))
	first, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "index", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}, {Ticket: "I", Stage: "read", Title: "Index", Description: "Index text", Size: "small"}}}
	owner, err := s.RecordPlan(planner, reader)
	must(err)
	must(s.AssignPlanning(work.Planner, edit))
	editor := work.ImplementationPlan{PlanningRequest: edit, Sequence: "after display", Parallel: "none", Verification: "verify edit", Alignment: "checked editor", Tickets: []work.PlannedTicket{{Ticket: "E", Stage: "edit", Title: "Edit", Description: "retain conflict", Size: "medium", Requires: []string{"T"}}}}
	other, err := s.RecordPlan(planner, editor)
	must(err)
	ref := work.StageRef{Stage: "read", Revision: read.Output}
	d := work.TicketDetail{Ticket: "E", Plans: []string{other.Revision}, Goal: "preserve user edits", Boundaries: "editor only", Sources: "reader", Verification: "check conflict", RequiresStages: []work.StageRef{ref}}
	dependent, err := s.Detail(planner, d)
	must(err)
	// Trying the claims must keep nothing: the same orders stay ready, in the
	// order the planner gave them, and only as many as fit together.
	ready := func(skip string, want ...string) {
		t.Helper()
		tried := map[string]bool{}
		all, err := s.Ready(nil)
		must(err)
		for _, o := range all.Ready {
			tried[o.Key()] = o.Ticket == skip
		}
		for range 2 {
			supply, err := s.Ready(tried)
			must(err)
			var got []string
			for _, o := range supply.Ready {
				got = append(got, o.Ticket)
			}
			if !slices.Equal(got, want) {
				t.Fatal("ready", got, "want", want)
			}
		}
	}
	deliver := func(id string, r work.DetailReceipt) {
		t.Helper()
		if !earlyReview { // There an older repair order comes first.
			ready("", id)
			ready(id)
		}
		a, err := s.Take(id, r.Revision)
		must(err)
		worker := work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: p.Manager.Home, ID: "worker-" + id}}
		must(s.Attach(worker))
		if id == "T" && !earlyReview {
			checkOpenContact(t, s, map[string]project.Session{"manager": p.Manager, "planner": planner, "coordinator": actor, "T/1": worker.Session})
		}
		if id == "T" {
			change, err := s.Submit(work.Merge{Attempt: a.Attempt, Who: "worker", Revision: id})
			must(err)
			must(s.EndTry(*change, work.MergeAnswer{Outcome: work.NotMerged, Commit: id}))
			if _, err = s.Take("E", dependent.Revision); !errors.Is(err, work.ErrDependency) {
				t.Fatal("a refused change released its dependent", err)
			}
		}
		worktest.Land(t, s, a.Attempt, "published-"+id)
	}
	deliverReader := func(id string) {
		r, err := s.Detail(planner, work.TicketDetail{Ticket: id, Plans: []string{owner.Revision}, Goal: "show note", Boundaries: "reader", Sources: "notes", Verification: "show original"})
		must(err)
		deliver(id, r)
	}
	deliverReader("T")
	assessment := work.StageAssessment{StageRef: ref, IntegratedVersion: "tip", Evidence: "checked CRLF and LF"}
	mainline := []string{"tip", "published-T"}
	before, err := work.Stage(p, ref.Stage, ref.Revision)
	must(err)
	if len(before.Tickets) != 1 || before.Tickets[0].CompletionEvidence != "on main at published-T" || before.Tickets[0].CompletedAt == "" {
		t.Fatal("wrong coordinator evidence", before)
	}
	if !slices.Equal(before.Unassigned, []string{"I"}) || before.Acceptance != nil || len(before.RequiredReviews) != 0 {
		t.Fatal(before)
	}
	if _, err = s.Assess(actor, assessment, mainline); err == nil {
		t.Fatal("undetailed planned work disappeared")
	}
	if earlyReview {
		// The manager can request a code review of the published portion now.
		// It is neither stage acceptance nor either of the later duties.
		early := work.CodeRequest{StageVersion: work.StageVersion{StageRef: ref, IntegratedVersion: "published-T"}, Key: "first", Assignment: "check the reader boundary"}
		if _, err = s.RequestCode(actor, early, []string{"published-T"}); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("wrong requester", err)
		}
		unrelated := early
		unrelated.IntegratedVersion = "unrelated"
		if _, err = s.RequestCode(p.Manager, unrelated, []string{"published-T"}); !errors.Is(err, work.ErrStale) {
			t.Fatal("review of a version that is not on main", err)
		}
		job, err := s.RequestCode(p.Manager, early, []string{"published-T"})
		must(err)
		againJob, err := s.RequestCode(p.Manager, early, []string{"published-T"})
		must(err)
		if againJob != job || job.Accepted != "" || job.Kind != work.CodeReview {
			t.Fatal(job)
		}
		early.Assignment = "changed"
		if _, err = s.RequestCode(p.Manager, early, []string{"published-T"}); !errors.Is(err, work.ErrChanged) {
			t.Fatal("changed request", err)
		}
		call, err := s.PrepareReview(job, []string{job.IntegratedVersion})
		must(err)
		if input := call.Input(); input.Request != "check the reader boundary" || input.Criteria != "preserve lines" || input.Architecture != "read notes" {
			t.Fatal(input)
		}
		startReview, err := s.TakeReview(call, t.TempDir())
		must(err)
		reviewer := project.Session{Home: p.Manager.Home, ID: "early-code"}
		must(s.AttachInitial(startReview, reviewer))
		earlyReceipt, err := s.RecordReview(reviewer, work.ReviewReport{ReviewJob: job, Findings: []work.Finding{{Condition: "last line", Evidence: "missing", Consequence: "lost content"}}})
		must(err)
		decision, err := s.DecideFinding(actor, work.FindingDecision{FindingRef: work.FindingRef{Report: earlyReceipt.Revision, Number: 1}, Disposition: "correct", Reason: "data loss", ClosingCondition: "show last line"})
		must(err)
		snapshot, err := work.Inspect(p)
		must(err)
		if len(snapshot.Reviews) != 1 || snapshot.Reviews[0].Report == nil {
			t.Fatal(snapshot.Reviews)
		}
		req := work.FixRequest{Decision: decision.Revision, Ticket: "repair", Title: "last line", Goal: "avoid loss", Boundaries: "reader", Sources: "notes", Verification: "check final line"}
		fix, err := s.IssueFix(actor, req)
		must(err)
		deliverReader("I")
		mainline = []string{"tip", "published-I", "published-T"}
		if _, err = s.Assess(actor, assessment, mainline); err == nil {
			t.Fatal("accepted with pending correction")
		}
		// A review that starts later still names only what is in its version.
		later, err := s.RequestCode(p.Manager, work.CodeRequest{StageVersion: early.StageVersion, Key: "second", Assignment: "again"}, []string{"published-T"})
		must(err)
		if call, err = s.PrepareReview(later, []string{later.IntegratedVersion}); err != nil || !slices.Equal(call.Input().Tickets, []string{"T"}) {
			t.Fatal("tickets outside the reviewed version", call.Input().Tickets, err)
		}
		deliver("repair", work.DetailReceipt{Revision: fix.Revision})
		if _, err = s.Assess(actor, assessment, mainline); err == nil {
			t.Fatal("accepted without publication of fix")
		}
		mainline = slices.Insert(mainline, 1, "published-repair")
		_, err = s.RecordRecheck(reviewer, work.Recheck{Decision: decision.Revision, IntegratedVersion: "published-repair", Result: "met", ConditionEvidence: "last line visible", AffectedBehavior: "original lines unchanged"})
		must(err)
		_, err = s.Assess(actor, assessment, mainline)
		must(err)
		_, err = s.IssueFix(actor, req)
		must(err)
		snapshot, err = work.Inspect(p)
		must(err)
		if len(snapshot.Reviews) != 4 || snapshot.Reviews[0].Accepted == "" || snapshot.Reviews[1].Accepted == "" || snapshot.Reviews[2].Report == nil {
			t.Fatal(snapshot.Reviews)
		}
		checkWithdrawnFix(t, p, s, read)
		return
	}
	// The coordinator is asked to judge the stage when its last ticket is on
	// main, not before, and the acceptance starts both reviews.
	if early := judged(t, s, work.Assessable); len(early) != 0 {
		t.Fatal("judged with work left", early)
	}
	deliverReader("I")
	if ripe := judged(t, s, work.Assessable); len(ripe) != 1 || ripe[0].To != "coordinator" || ripe[0].Subject != ref.Stage || ripe[0].Design != ref.Revision || ripe[0].Version != "published-I" {
		t.Fatal(ripe)
	}
	if due := starting(t, s, work.FunctionalQA, work.CodeReview); len(due) != 0 {
		t.Fatal("review before acceptance", due)
	}
	if _, err = s.Assess(actor, assessment, mainline); err == nil || err.Error() != "assessed version does not contain ticket I" {
		t.Fatal("a ticket that is not in the history:", err)
	}
	mainline = []string{"tip", "published-I", "published-T"}
	if _, err = s.Assess(p.Manager, assessment, mainline); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	unproven, earlier := assessment, assessment
	unproven.Evidence = ""
	if _, err = s.Assess(actor, unproven, mainline); err == nil {
		t.Fatal("accepted without evidence")
	}
	earlier.IntegratedVersion = "published-T"
	if _, err = s.Assess(actor, earlier, mainline[2:]); err == nil || err.Error() != "assessed version does not contain ticket I" {
		t.Fatal("a version from before a ticket:", err)
	}
	// The pause holds back the reviews, not the judgment.
	must(s.Pause(p.Manager, true))
	receipt, err := s.Assess(actor, assessment, mainline)
	must(err)
	for _, due := range starting(t, s, work.FunctionalQA, work.CodeReview) {
		if _, err = s.PrepareReview(due.Review, []string{"tip", "published-I", "published-T"}); !errors.Is(err, work.ErrPaused) {
			t.Fatal("review started during the pause", err)
		}
	}
	must(s.Pause(p.Manager, false))
	if due := starting(t, s, work.FunctionalQA, work.CodeReview); len(due) != 2 || len(judged(t, s, work.Assessable)) != 0 || len(judged(t, s, work.Accepted)) != 1 {
		t.Fatal(due)
	}
	again, err := s.Assess(actor, assessment, mainline)
	must(err)
	if again != receipt || receipt.Criteria != "preserve lines" || receipt.Assessor != actor.ID {
		t.Fatal(receipt)
	}
	unproven.Evidence = "different"
	if _, err = s.Assess(actor, unproven, mainline); !errors.Is(err, work.ErrChanged) {
		t.Fatal("changed acceptance", err)
	}
	after, err := work.Stage(p, ref.Stage, ref.Revision)
	must(err)
	if len(after.Unassigned) != 0 || after.Acceptance == nil || *after.Acceptance != receipt || !slices.Equal(after.RequiredReviews, []string{"functional-qa", "code-review"}) {
		t.Fatal(after)
	}
	t.Run("independent review duties", func(t *testing.T) { checkIndependentReviews(t, p, s, receipt) })
	deliver("E", dependent)
	editAssessment := work.StageAssessment{StageRef: work.StageRef{Stage: "edit", Revision: edit.Output}, IntegratedVersion: "next", Evidence: "checked editing"}
	view, err := work.Stage(p, "edit", edit.Output)
	must(err)
	if len(view.Prerequisites) != 1 || view.Prerequisites[0].IntegratedVersion != "tip" {
		t.Fatal(view.Prerequisites)
	}
	_, err = s.Assess(actor, editAssessment, []string{"next", "published-E"})
	must(err)
	reader.Previous = owner.Revision
	reader.Tickets = append(reader.Tickets, work.PlannedTicket{Ticket: "N", Stage: "read", Title: "New scope", Description: "more", Size: "small"})
	if _, err = s.RecordPlan(planner, reader); err == nil {
		t.Fatal("accepted stage gained new planned work")
	}
	checkWithdrawnFix(t, p, s, read)
}

func TestSharedTicketCannotHideAcceptanceCycle(t *testing.T) {
	p, s, read, edit := planningPair(t, "edit") // edit already requires read
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	plan := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	owner, err := s.RecordPlan(planner, plan)
	must(err)
	must(s.AssignPlanning(work.Planner, edit))
	plan.PlanningRequest = edit
	plan.Tickets = nil
	plan.Shared = []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: owner.Revision}}
	if _, err = s.RecordPlan(planner, plan); err == nil {
		t.Fatal("planned stages that need each other")
	}
}
