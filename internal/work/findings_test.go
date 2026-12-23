package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func checkFindingDecisions(t *testing.T, p project.Project, s *work.Store, receipt work.ReviewReceipt) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	coordinator := project.Session{Home: p.Manager.Home, ID: "coordinator"}
	first := work.FindingDecision{FindingRef: work.FindingRef{Report: receipt.Revision, Number: 1}, Disposition: "correct", Reason: "last line unreachable"}
	if _, err := s.DecideFinding(coordinator, first); err == nil {
		t.Fatal("correction without closing condition")
	}
	first.ClosingCondition = "index exposes the last line even without terminator"
	for _, actor := range []project.Session{p.Manager, {Home: p.Manager.Home, ID: "code"}} {
		if _, err := s.DecideFinding(actor, first); !errors.Is(err, work.ErrAuthority) {
			t.Fatal(err)
		}
	}
	second := work.FindingDecision{FindingRef: work.FindingRef{Report: receipt.Revision, Number: 2}, Disposition: "refer", Reason: "possible design departure"}
	referral, err := s.DecideFinding(coordinator, second)
	must(err)
	follow := second
	follow.Previous = referral.Revision
	follow.Disposition = "investigate"
	follow.Reason = "compare original examples"
	if _, err = s.DecideFinding(coordinator, follow); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	next, err := s.DecideFinding(p.Manager, follow)
	must(err)
	if next.Previous != referral.Revision || next.DecidedBy != p.Manager.ID {
		t.Fatal(next)
	}
	old, err := s.DecideFinding(coordinator, second)
	must(err)
	if old != referral {
		t.Fatal("replay displaced referral")
	}
	wrong := first
	wrong.Number = 3
	if _, err = s.DecideFinding(coordinator, wrong); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	wrong = first
	wrong.Previous = next.Revision
	if _, err = s.DecideFinding(coordinator, wrong); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	correction, err := s.DecideFinding(coordinator, first)
	must(err)
	again, err := s.DecideFinding(coordinator, first)
	must(err)
	if again != correction {
		t.Fatal(again)
	}
	first.ClosingCondition = "weaker condition"
	if _, err = s.DecideFinding(coordinator, first); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.FindingDecisions) != 3 || len(inv.Attempts) != 0 {
		t.Fatal(inv.FindingDecisions)
	}
	req := work.FixRequest{Decision: correction.Revision, Ticket: "T", Title: "Retain last line", Goal: "make final line reachable", Size: "small", Boundaries: "index", Sources: "reader", Verification: "load without terminator"}
	if _, err = s.IssueFix(coordinator, req); !errors.Is(err, work.ErrOwned) {
		t.Fatal("reopened original ticket", err)
	}
	req.Ticket = "E"
	if _, err = s.IssueFix(coordinator, req); !errors.Is(err, work.ErrOwned) {
		t.Fatal("stole planner ticket", err)
	}
	req.Ticket = "F"
	req.Size = "" // a direct correction needs no estimate to take one slot
	if _, err = s.IssueFix(p.Manager, req); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	order, err := s.IssueFix(coordinator, req)
	must(err)
	replay, err := s.IssueFix(coordinator, req)
	must(err)
	if order.PostAcceptance == nil || order.PostAcceptance.Reviewer != "code" || *order.PostAcceptance != *replay.PostAcceptance || order.PostAcceptance.Finding != receipt.Revision+"#1" || order.Acceptance != order.PostAcceptance.ClosingCondition {
		t.Fatal(order)
	}
	req.Ticket = "another"
	if _, err = s.IssueFix(coordinator, req); !errors.Is(err, work.ErrChanged) {
		t.Fatal("duplicate fix", err)
	}
	stage, err := work.Stage(p, order.Stage, order.Revision)
	must(err)
	if len(stage.Tickets) != 2 || len(stage.PostAcceptance) != 1 || stage.Acceptance == nil || stage.PostAcceptance[0].Order.Ticket != "F" {
		t.Fatal(stage)
	}
	reviewer := project.Session{Home: p.Manager.Home, ID: "code"}
	if _, _, err = s.ReviewFix(reviewer, correction.Revision); !errors.Is(err, work.ErrDependency) {
		t.Fatal("premature recheck", err)
	}
	a, err := s.Take("F", order.Revision)
	must(err)
	first.Previous = correction.Revision
	if _, err = s.DecideFinding(coordinator, first); !errors.Is(err, work.ErrOwned) {
		t.Fatal("displaced an active correction", err)
	}
	must(s.MayRun(a.Attempt))
	if a.Number != 1 || a.Order.PostAcceptance == nil {
		t.Fatal(a)
	}
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "tip", Session: project.Session{Home: p.Manager.Home, ID: "worker-F"}}))
	_, err = s.Record(work.Submission{Attempt: a.Attempt, Revision: "fixed", Run: "verify"}, "index")
	must(err)
	_, _, err = s.BeginLanding(a.Attempt)
	must(err)
	must(s.Observe(a.Attempt, work.Observation{Base: "tip", QueueID: "queue-F", Combined: "published-F", Evidence: "checked"}))
	after, err := work.Stage(p, order.Stage, order.Revision)
	must(err)
	if *after.Acceptance != *stage.Acceptance || len(after.PostAcceptance[0].Attempts) != 1 || after.PostAcceptance[0].CompletionEvidence == "" {
		t.Fatal(after)
	}

	original, version, err := s.ReviewFix(reviewer, correction.Revision)
	must(err)
	if version != "published-F" || original.Acceptance != order.Acceptance {
		t.Fatal(original, version)
	}
	// The landed fix goes back to the reviewer who found the problem, with the
	// condition agreed before the work, until that reviewer has checked it.
	owes := func(want bool) {
		t.Helper()
		all, err := s.Owed()
		must(err)
		var found bool
		for _, o := range all {
			if o.Decision == correction.Revision {
				found = o.Kind == work.Review && *o.Session == reviewer && o.Subject == version && o.Reason == order.Acceptance
				if !found {
					t.Fatal(o)
				}
			}
		}
		if found != want {
			t.Fatal("recheck owed", found, "want", want)
		}
	}
	owes(true)
	check := work.Recheck{Decision: correction.Revision, IntegratedVersion: "tip", Result: "met", ConditionEvidence: "last line reachable", AffectedBehavior: "empty and terminated lines intact"}
	if _, err = s.RecordRecheck(reviewer, check); !errors.Is(err, work.ErrStale) {
		t.Fatal("previous version", err)
	}
	check.IntegratedVersion = version
	for _, wrong := range []project.Session{coordinator, p.Manager, {Home: t.TempDir(), ID: reviewer.ID}, {Home: p.Manager.Home, ID: "qa"}} {
		if _, err = s.RecordRecheck(wrong, check); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("wrong rechecker", err)
		}
	}
	closed, err := s.RecordRecheck(reviewer, check)
	must(err)
	owes(false)
	repeated, err := s.RecordRecheck(reviewer, check)
	must(err)
	if repeated != closed {
		t.Fatal("lost receipt")
	}
	check.Result = "unresolved"
	if _, err = s.RecordRecheck(reviewer, check); !errors.Is(err, work.ErrChanged) {
		t.Fatal("replaced recheck", err)
	}
	inv, err = work.Inspect(p)
	must(err)
	status := inv.FindingDecisions[2]
	if status.Fix == nil || status.Fix.Recheck == nil || *status.Fix.Recheck != closed || status.Fix.IntegratedVersion != version {
		t.Fatal(status)
	}
	// The recheck is evidence, not a substitute for a judgment about usability.
	judgment := work.FindingDecision{FindingRef: first.FindingRef, Previous: correction.Revision, Disposition: "refer", Reason: "is the last line easy to find?"}
	referred, err := s.DecideFinding(coordinator, judgment)
	must(err)
	if told := judged(t, s, work.Referred); len(told) != 1 || told[0].To != "manager" || told[0].Number != 1 {
		t.Fatal(told)
	}
	judgment.Previous, judgment.Disposition, judgment.Reason = referred.Revision, "close", "matches the original navigation example"
	if _, err = s.DecideFinding(coordinator, judgment); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("coordinator decided a referred issue", err)
	}
	decision, err := s.DecideFinding(p.Manager, judgment)
	must(err)
	if decision.DecidedBy != p.Manager.ID || decision.Previous != referred.Revision {
		t.Fatal(decision)
	}
	if told := judged(t, s, work.Referred); len(told) != 0 {
		t.Fatal("a decided referral is still open", told)
	}
	check.Result = "met"
	if original, err := s.RecordRecheck(reviewer, check); err != nil || original != closed {
		t.Fatal("lost reviewer evidence", err)
	}

	// Reassess the referred issue before a worker takes it. A retried
	// issuance can identify the old ticket, but cannot make it eligible.
	follow.Previous = next.Revision
	follow.Disposition = "correct"
	follow.ClosingCondition = "preserve accents"
	fix, err := s.DecideFinding(p.Manager, follow)
	must(err)
	req = work.FixRequest{Decision: fix.Revision, Ticket: "G", Title: "Accents", Goal: "retain accents", Size: "small", Boundaries: "reader", Sources: "example", Verification: "read example"}
	pending, err := s.IssueFix(coordinator, req)
	must(err)
	follow.Previous = fix.Revision
	follow.Disposition = "investigate"
	follow.ClosingCondition = ""
	follow.Reason = "conflicting examples"
	_, err = s.DecideFinding(p.Manager, follow)
	must(err)
	if replay, err := s.IssueFix(coordinator, req); err != nil || replay.Ticket != pending.Ticket {
		t.Fatal(replay, err)
	}
	if _, err = s.Take(pending.Ticket, pending.Revision); !errors.Is(err, work.ErrStale) {
		t.Fatal("obsolete correction admitted", err)
	}

	// Once referred, a finding is the manager's. Only the coordinator can order
	// the correction, so each of the two must hear what the other cannot do.
	decide := func(disposition, condition string) work.FindingReceipt {
		t.Helper()
		all, err := work.Inspect(p)
		must(err)
		for _, d := range all.FindingDecisions {
			if d.FindingRef == follow.FindingRef {
				follow.Previous = d.Revision
			}
		}
		follow.Disposition, follow.ClosingCondition, follow.Reason = disposition, condition, "after "+follow.Previous
		if _, err = s.DecideFinding(coordinator, follow); !errors.Is(err, work.ErrAuthority) {
			t.Fatal("coordinator decided a referred issue", err)
		}
		r, err := s.DecideFinding(p.Manager, follow)
		must(err)
		return r
	}
	correctAgain := func(ticket string) (work.FindingReceipt, work.Attempt) {
		t.Helper()
		r := decide("correct", "accents survive "+ticket)
		if told := judged(t, s, work.ToCorrect); len(told) != 1 || told[0].To != "coordinator" || told[0].Number != follow.Number {
			t.Fatal(told)
		}
		order, err := s.IssueFix(coordinator, work.FixRequest{Decision: r.Revision, Ticket: ticket, Title: "Accents", Goal: "retain accents", Size: "small", Boundaries: "reader", Sources: "example", Verification: "read example"})
		must(err)
		if told := judged(t, s, work.ToCorrect); len(told) != 0 {
			t.Fatal("ordered and still told", told)
		}
		a, err := s.Take(ticket, order.Revision)
		must(err)
		must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "tip", Session: project.Session{Home: p.Manager.Home, ID: "worker-" + ticket}}))
		return r, a.Attempt
	}
	land := func(a work.Attempt) {
		t.Helper()
		_, err := s.Record(work.Submission{Attempt: a, Revision: "commit-" + a.Ticket, Run: "run"}, "reader")
		must(err)
		_, _, err = s.BeginLanding(a)
		must(err)
		must(s.Observe(a, work.Observation{Base: "tip", QueueID: "queue-" + a.Ticket, Combined: "published-" + a.Ticket, Evidence: "checked"}))
	}
	owedFor := func(decision string) bool {
		t.Helper()
		all, err := s.Owed()
		must(err)
		return slices.ContainsFunc(all, func(o work.Owed) bool { return o.Decision == decision })
	}
	r, attempt := correctAgain("H")
	land(attempt)
	_, err = s.RecordRecheck(reviewer, work.Recheck{Decision: r.Revision, IntegratedVersion: "published-H", Result: "unresolved", ConditionEvidence: "still lost", AffectedBehavior: "none"})
	must(err)
	if told := judged(t, s, work.Unresolved); len(told) != 1 || told[0].To != "manager" {
		t.Fatal("told someone who may not decide", told)
	}
	// The reviewer may never come back. The decision does not wait for it.
	r, attempt = correctAgain("J")
	land(attempt)
	if !owedFor(r.Revision) {
		t.Fatal("no recheck owed")
	}
	decide("investigate", "")
	if owedFor(r.Revision) {
		t.Fatal("recheck of a superseded decision")
	}
	if told := judged(t, s, work.Unresolved); len(told) != 0 {
		t.Fatal(told)
	}
	// If it does come back, what it found is news even now.
	_, err = s.RecordRecheck(reviewer, work.Recheck{Decision: r.Revision, IntegratedVersion: "published-J", Result: "unresolved", ConditionEvidence: "still lost", AffectedBehavior: "none"})
	must(err)
	if told := judged(t, s, work.Unresolved); len(told) != 1 || told[0].To != "manager" {
		t.Fatal(told)
	}
	open := ask(t, p, (*work.Store).OpenFindings)
	if len(open) != 1 || open[0].Number != 2 || open[0].State != work.CorrectionUnresolved || open[0].Decider != work.Manager {
		t.Fatal(open)
	}
}

// A withdrawn correction gets no recheck, and must not hold its finding.
func checkWithdrawnFix(t *testing.T, p project.Project, s *work.Store, design work.PlanningRequest) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv, err := work.Inspect(p)
	must(err)
	// Whoever decides about the finding hears that it has no correction now. A
	// manager who took the finding over withdrew the correction as well.
	open, decider, told := inv.FindingDecisions[len(inv.FindingDecisions)-1], p.Manager, 0
	referred := map[work.FindingRef]bool{}
	for _, d := range inv.FindingDecisions {
		referred[d.FindingRef] = referred[d.FindingRef] || d.Disposition == "refer"
	}
	for _, d := range inv.FindingDecisions {
		if !referred[d.FindingRef] {
			open, decider, told = d, project.Session{Home: p.Manager.Home, ID: "coordinator"}, 1
		}
	}
	d := work.FindingDecision{FindingRef: open.FindingRef, Previous: open.Revision, Disposition: "correct", ClosingCondition: "accents survive", Reason: "once more"}
	r, err := s.DecideFinding(decider, d)
	must(err)
	order, err := s.IssueFix(project.Session{Home: p.Manager.Home, ID: "coordinator"}, work.FixRequest{Decision: r.Revision, Ticket: "K", Title: "Accents", Goal: "retain accents", Size: "small", Boundaries: "reader", Sources: "example", Verification: "read example"})
	must(err)
	a, err := s.Take("K", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "tip", Session: project.Session{Home: p.Manager.Home, ID: "worker-K"}}))
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: design.Output, Assignment: design.Job, Previous: design.Release, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	d.Previous, d.Disposition, d.ClosingCondition = r.Revision, "dismiss", ""
	if _, err = s.DecideFinding(decider, d); !errors.Is(err, work.ErrOwned) {
		t.Fatal("displaced a started correction", err)
	}
	must(s.DecideStarted(p.Manager, work.StartedDecision{Ticket: "K", Decision: "withdraw", Reason: "the wrong way"}))
	if got := judged(t, s, work.Withdrawn); len(got) != told || told != 0 && got[0].To != "coordinator" {
		t.Fatal(got)
	}
	_, err = s.DecideFinding(decider, d)
	must(err)
	if got := judged(t, s, work.Withdrawn); len(got) != 0 {
		t.Fatal("decided and still told", got)
	}
}

func starting(t *testing.T, s *work.Store, kinds ...string) (found []work.FirstStart) {
	t.Helper()
	all, err := s.FirstStarts()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if slices.Contains(kinds, f.Kind) {
			found = append(found, f)
		}
	}
	return found
}

func judged(t *testing.T, s *work.Store, kind string) (found []work.Judgment) {
	t.Helper()
	all, err := s.Judgments()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range all {
		if j.Kind == kind {
			found = append(found, j)
		}
	}
	return found
}
