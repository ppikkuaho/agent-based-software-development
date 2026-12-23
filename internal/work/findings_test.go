package work_test

import (
	"errors"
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
