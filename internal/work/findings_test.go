package work_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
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
	if _, err := s.DecideFinding(project.Session{Home: p.Manager.Home, ID: "code"}, first); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	second := work.FindingDecision{FindingRef: work.FindingRef{Report: receipt.Revision, Number: 2}, Disposition: "refer", Reason: "possible design departure"}
	referral, err := s.DecideFinding(coordinator, second)
	must(err)
	follow := second
	follow.Previous = referral.Revision
	follow.Disposition = "investigate"
	follow.Reason = "compare original examples"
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
	if _, err = s.DecideFinding(coordinator, wrong); err == nil {
		t.Fatal("followed the decision on another finding")
	}
	correction, err := s.DecideFinding(coordinator, first)
	must(err)
	again, err := s.DecideFinding(coordinator, first)
	must(err)
	if again != correction {
		t.Fatal(again)
	}
	first.ClosingCondition = "weaker condition"
	if _, err = s.DecideFinding(coordinator, first); err == nil {
		t.Fatal("replaced a decision without naming it")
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
	// The coordinator names files as the planner does: a wrong path is refused, the others reach the implementer's order.
	req.Files = []string{"../notes"}
	if _, err = s.IssueFix(coordinator, req); err == nil || !strings.Contains(err.Error(), "from the root of the repository") {
		t.Fatal(err)
	}
	req.Files = []string{"docs/page.md"}
	// Nor can a correction go around the list of models.
	req.Model = "small"
	allow(t, p, `{}`)
	if _, err = s.IssueFix(coordinator, req); err == nil || !strings.Contains(err.Error(), "allows []") {
		t.Fatal(err)
	}
	allow(t, p, `{"Models":[{"Model":"small"}]}`)
	order, err := s.IssueFix(coordinator, req)
	must(err)
	if order.Model != "small" {
		t.Fatal(order)
	}
	replay, err := s.IssueFix(coordinator, req)
	must(err)
	if order.PostAcceptance == nil || order.PostAcceptance.Reviewer != "code" || !reflect.DeepEqual(order.PostAcceptance, replay.PostAcceptance) || order.PostAcceptance.Finding != receipt.Revision+"#1" || order.Acceptance != order.PostAcceptance.ClosingCondition {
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
	if !slices.Equal(a.Order.Files, req.Files) {
		t.Fatal(a.Order.Files)
	}
	must(s.MayRun(a.Attempt))
	if a.Number != 1 || a.Order.PostAcceptance == nil {
		t.Fatal(a)
	}
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "tip", Session: project.Session{Home: p.Manager.Home, ID: "worker-F"}}))
	worktest.Land(t, s, a.Attempt, "published-F")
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
		// Whoever looks for a name sees the reviewer while it owes something.
		for _, all := range []bool{false, true} {
			peers, err := s.Peers(p.Manager, all)
			must(err)
			if slices.ContainsFunc(peers, func(p work.Peer) bool { return p.Session == reviewer.ID }) != (want || all) {
				t.Fatal("peers", peers, "all", all, "owed", want)
			}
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

	// Only the coordinator can order a correction, so it must hear of one that
	// the manager decided.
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
	land := func(a work.Attempt) { t.Helper(); worktest.Land(t, s, a, "published-"+a.Ticket) }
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
		t.Fatal("a referred finding waits for the manager", told)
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
	open, decider := inv.FindingDecisions[len(inv.FindingDecisions)-1], p.Manager
	referred := map[work.FindingRef]bool{}
	for _, d := range inv.FindingDecisions {
		referred[d.FindingRef] = referred[d.FindingRef] || d.Disposition == "refer"
	}
	for _, d := range inv.FindingDecisions {
		if !referred[d.FindingRef] {
			open, decider = d, project.Session{Home: p.Manager.Home, ID: "coordinator"}
		}
	}
	// Its stage is accepted, so it can be corrected whatever becomes of the design.
	hold, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: design.Output, Assignment: design.Job, Previous: design.Release, Decision: "hold", Reason: "question", Evidence: "asked"})
	must(err)
	d := work.FindingDecision{FindingRef: open.FindingRef, Previous: open.Revision, Disposition: "correct", ClosingCondition: "accents survive", Reason: "once more"}
	r, err := s.DecideFinding(decider, d)
	must(err)
	order, err := s.IssueFix(project.Session{Home: p.Manager.Home, ID: "coordinator"}, work.FixRequest{Decision: r.Revision, Ticket: "K", Title: "Accents", Goal: "retain accents", Size: "small", Boundaries: "reader", Sources: "example", Verification: "read example"})
	must(err)
	if _, err = s.Take("K", order.Revision); !errors.Is(err, work.ErrHalted) {
		t.Fatal("started during the hold", err)
	}
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: design.Output, Assignment: design.Job, Previous: hold.Ref, Decision: "release", Reason: "answered", Evidence: "same"})
	must(err)
	a, err := s.Take("K", order.Revision)
	must(err)
	must(s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "tip", Session: project.Session{Home: p.Manager.Home, ID: "worker-K"}}))
	d.Previous, d.Disposition, d.ClosingCondition = r.Revision, "dismiss", ""
	must(s.End(decider, work.Ended{Ticket: "K", Reason: "the wrong way"}, false))
	_, err = s.DecideFinding(decider, d)
	must(err)
}

// Neither who decided before, nor a pause, nor a correction that is under way
// keeps the manager or the coordinator from deciding about a finding.
func TestBothDecideAboutAnyFinding(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 2))
	f.land(f.start("T", f.order(f.plan(f.read, "read", "", "T", "U"), "T")).Attempt)
	job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-T"}, Key: "k", Assignment: "look"}, []string{"main-T"})
	f.must(err)
	finding := work.Finding{Condition: "last line", Evidence: "lost", Consequence: "missing"}
	report := f.report(job, "code", finding, finding)
	latest := map[int]string{}
	// Each has a closing condition, which only a correction needs.
	decide := func(who project.Session, number int, disposition string) string {
		t.Helper()
		r, err := f.s.DecideFinding(who, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: number}, Previous: latest[number], Disposition: disposition, Reason: "r", ClosingCondition: "it is there"})
		f.must(err)
		latest[number] = r.Revision
		return r.Revision
	}
	told := func(numbers ...int) {
		t.Helper()
		var got []int
		for _, j := range judged(t, f.s, work.ToCorrect) {
			got = append(got, j.Number)
		}
		if !slices.Equal(got, numbers) {
			t.Fatal("the coordinator is told to correct", got, "want", numbers)
		}
	}
	fix := func(number int, ticket string) string {
		t.Helper()
		o, err := f.s.IssueFix(f.coordinator, work.FixRequest{Decision: latest[number], Ticket: ticket, Title: "Title " + ticket, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
		f.must(err)
		return o.Revision
	}

	f.must(f.s.Pause(f.p.Manager, true))
	decide(f.p.Manager, 1, "investigate") // nobody referred it
	decide(f.coordinator, 2, "refer")
	decide(f.coordinator, 2, "investigate")
	decisions(t, f.p, "manager: under investigation read", "coordinator: under investigation read")
	decide(f.coordinator, 2, "correct")
	told()
	first := decide(f.p.Manager, 1, "correct")
	told(1)
	_, err = f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Disposition: "dismiss", Reason: "crossed"})
	if err == nil || !strings.Contains(err.Error(), first) {
		t.Fatal("a decision that crossed the latest:", err)
	}
	started, waits := fix(1, "F"), fix(2, "G")
	told()
	if _, err = f.s.Take("F", started); !errors.Is(err, work.ErrPaused) {
		t.Fatal("started during the pause", err)
	}
	f.must(f.s.Pause(f.p.Manager, false))

	f.start("F", started)
	decide(f.coordinator, 1, "dismiss")
	decide(f.p.Manager, 2, "dismiss")
	if _, err = f.s.Take("G", waits); !errors.Is(err, work.ErrStale) {
		t.Fatal("a correction started after its decision was replaced", err)
	}
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "F", Reason: "stuck"}, true))
	a, err := f.s.Take("F", "")
	f.must(err)
	f.must(f.s.Attach(work.Target{Attempt: a.Attempt, Root: t.TempDir(), Base: "main", Session: project.Session{Home: f.p.Manager.Home, ID: "second"}}))
	f.must(f.s.MayRun(a.Attempt))
	f.must(f.s.MayMerge(work.Merge{Attempt: a.Attempt}))
	f.land(a.Attempt)
	crossed := decide(f.coordinator, 1, "correct")
	newer := decide(f.p.Manager, 1, "dismiss")
	_, err = f.s.IssueFix(f.coordinator, work.FixRequest{Decision: crossed, Ticket: "H", Title: "t", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"})
	if err == nil || !strings.Contains(err.Error(), newer) {
		t.Fatal("a correction that crossed the latest decision:", err)
	}
	_, err = f.s.DecideFinding(f.p.Manager, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: 1}, Previous: newer, Disposition: "refer", Reason: "r"})
	if err == nil || !strings.Contains(err.Error(), "only the coordinator refers") {
		t.Fatal("the manager referred to itself:", err)
	}
	if open := ask(t, f.p, (*work.Store).OpenFindings); len(open) != 0 {
		t.Fatal("dismissed and still open", open)
	}
	// For the key figures: the first was corrected by F, whatever was decided later. G never started.
	if h := ask(t, f.p, (*work.Store).History); !h.Findings[0].Corrected || h.Findings[1].Corrected {
		t.Fatal("which findings led to a correction", h.Findings)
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

// Whoever knows which ticket a fault came from can say so. A name that cannot
// be meant is refused with those that can, and refuses no later report. The
// correction of the fault takes the mark of that ticket.
func TestFaultNamesItsTicket(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 3))
	plan := f.plan(f.read, "read", "", "T", "U", "V", "W")
	raw, err := f.p.Revision(plan)
	f.must(err)
	var marked work.ImplementationPlan
	f.must(json.Unmarshal([]byte(raw), &marked))
	yes, no := true, false
	marked.Previous, marked.Tickets[0].Sensitive, marked.Tickets[1].Sensitive = plan, &no, &yes
	again, err := f.s.RecordPlan(f.planner, marked)
	f.must(err)
	plan = again.Revision
	f.land(f.start("T", f.order(plan, "T")).Attempt)
	f.start("U", f.order(plan, "U"))
	f.order(plan, "V")
	f.start("W", f.order(plan, "W"))
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "W", Reason: "not needed"}, false))
	d := work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "a fault", Acceptance: "it works", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v", FromTicket: "V"}
	refused := func(err error, names string) {
		t.Helper()
		if err == nil || !strings.HasSuffix(err.Error(), ": "+names) {
			t.Fatal(err)
		}
	}
	_, err = f.s.Detail(f.planner, d)
	refused(err, "T, U")
	d.FromTicket = "T"
	r, err := f.s.Detail(f.planner, d)
	f.must(err)
	a, err := f.s.Take("D", r.Revision)
	f.must(err)
	if a.Order.FromTicket != "T" {
		t.Fatal(a.Order)
	}

	job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-T"}, Key: "k", Assignment: "look"}, []string{"main-T"})
	f.must(err)
	call, err := f.s.PrepareReview(job, []string{"main-T"})
	f.must(err)
	launch, err := f.s.TakeReview(call, t.TempDir())
	f.must(err)
	reviewer := project.Session{Home: f.p.Manager.Home, ID: "code"}
	f.must(f.s.AttachInitial(launch, reviewer))
	unknown := work.Finding{Condition: "c", Evidence: "e", Consequence: "q"}
	known := unknown
	report := work.ReviewReport{ReviewJob: job, Findings: []work.Finding{unknown, known, unknown}}
	for _, name := range []string{"V", "D", "W"} { // not started; of another stage; withdrawn
		report.Findings[1].FromTicket = name
		_, err = f.s.RecordReview(reviewer, report)
		refused(err, "T, U")
	}
	report.Findings[1].FromTicket, report.Findings[2].FromTicket = "U", "T"
	receipt, err := f.s.RecordReview(reviewer, report)
	f.must(err)
	marks := map[string]*bool{"F1": nil, "F2": &yes, "F3": &no}
	for i := range report.Findings {
		decided, err := f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: receipt.Revision, Number: i + 1}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"})
		f.must(err)
		fix := work.FixRequest{Decision: decided.Revision, Ticket: fmt.Sprintf("F%d", i+1), Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
		for range 2 { // The same request again gets the same order.
			o, err := f.s.IssueFix(f.coordinator, fix)
			f.must(err)
			if !reflect.DeepEqual(o.Sensitive, marks[fix.Ticket]) {
				t.Fatal(o)
			}
		}
	}
	h := ask(t, f.p, (*work.Store).History)
	i := slices.IndexFunc(h.Tickets, func(k work.TicketHistory) bool { return k.Ticket == "D" })
	if h.Findings[0].FromTicket != "" || h.Findings[1].FromTicket != "U" || h.Tickets[i].FromTicket != "T" {
		t.Fatal("the history has other tickets", h.Findings, h.Tickets[i])
	}
	for _, k := range h.Tickets {
		if mark, fix := marks[k.Ticket]; fix && !reflect.DeepEqual(k.Sensitive, mark) {
			t.Fatal("the history has another mark", k)
		}
	}
}

// Protects: the key figures count a refusal of the earlier merge queue against
// its ticket, but not one where the machinery had failed. No code writes these
// rows any more, so nothing else would notice.
func TestRefusalsOfTheEarlierQueue(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	f.land(f.start("T", f.order(f.plan(f.read, "read", "", "T"), "T")).Attempt)
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()
	for observation, want := range map[string]bool{
		`{"Failure":"merge-conflict","Evidence":"merge conflict: a.go"}`:           true,
		`{"Failure":"refused","Evidence":"infrastructure: gui2-go gate exited 2"}`: false,
		`{"Failure":"","Evidence":"run-1"}`:                                        false,
	} {
		_, err = db.Exec(`UPDATE landings SET observation=?`, observation)
		f.must(err)
		if a := ask(t, f.p, (*work.Store).History).Tickets[0].Attempts[0]; a.Refused != want {
			t.Error(observation, a.Refused)
		}
	}
}

// Protects: no finding is lost when one order corrects several. Those in Also
// are closed with it, the first alone waits for the recheck or comes back, a
// refusal changes nothing, and the key figures count each of them.
func TestOneOrderCorrectsSeveralFindings(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 3))
	f.land(f.start("T", f.order(f.plan(f.read, "read", "", "T"), "T")).Attempt)
	version := work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-T"}
	for _, how := range []string{"met", "unresolved", "withdrawn", "replaced"} {
		job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: version, Key: how, Assignment: "look"}, []string{"main-T"})
		f.must(err)
		var findings []work.Finding
		for _, n := range []string{"1", "2", "3"} {
			findings = append(findings, work.Finding{Condition: how + " condition " + n, Evidence: how + " evidence " + n, Consequence: how + " consequence " + n})
		}
		report := f.report(job, "code-"+how, findings...)
		latest := func(number int) (revision string) {
			inv, err := work.Inspect(f.p)
			f.must(err)
			for _, d := range inv.FindingDecisions {
				if d.Report == report && d.Number == number {
					revision = d.Revision
				}
			}
			return revision
		}
		request := func(number int, ticket string, also ...int) work.FixRequest {
			t.Helper()
			d, err := f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: number}, Previous: latest(number), Disposition: "correct", Reason: "for " + ticket, ClosingCondition: "all are there"})
			f.must(err)
			return work.FixRequest{Decision: d.Revision, Ticket: ticket, Title: ticket, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v", Also: also}
		}
		refused := func(req work.FixRequest, why string) {
			t.Helper()
			before := contents(t, f.p)
			if _, err := f.s.IssueFix(f.coordinator, req); err == nil || !strings.Contains(err.Error(), why) {
				t.Fatal(why, err)
			}
			if contents(t, f.p) != before {
				t.Fatal("a refusal left something behind:", why)
			}
		}
		open := func(want ...string) {
			t.Helper()
			var got []string
			for _, o := range ask(t, f.p, (*work.Store).OpenFindings) {
				if o.Report == report {
					got = append(got, fmt.Sprintf("%d %s", o.Number, o.State))
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s: open %q, want %q", how, got, want)
			}
		}
		corrected := func(want bool) {
			t.Helper()
			n := 0
			for _, x := range ask(t, f.p, (*work.Store).History).Findings {
				if x.Report != report {
					continue
				}
				n++
				if x.Corrected != want {
					t.Fatal(how, "corrected", x.Number, x.Corrected)
				}
				if reason := fmt.Sprintf("Corrected together with finding 1 in ticket %s.", how); x.Number > 1 && (x.Disposition != "close" || x.Reason != reason) {
					t.Fatal(x.Disposition, x.Reason)
				}
			}
			if n != 3 {
				t.Fatal(n)
			}
		}

		req := request(1, how, 2, 4)
		refused(req, "finding 4 in Also")
		req.Also = []int{2, 2}
		refused(req, "finding 2")
		req.Also = []int{1}
		refused(req, "finding 1")
		req.Also = []int{2, 3}
		order, err := f.s.IssueFix(f.coordinator, req)
		f.must(err)
		for _, x := range findings {
			if !strings.Contains(order.Sources, x.Condition+"\n"+x.Evidence+"\n"+x.Consequence) {
				t.Fatal(order.Sources)
			}
		}
		link := order.PostAcceptance
		if how == "met" {
			link = order.BeforeAcceptance
		}
		if link == nil || !slices.Equal(link.Also, req.Also) {
			t.Fatal(link)
		}
		before := contents(t, f.p)
		if again, err := f.s.IssueFix(f.coordinator, req); err != nil || !reflect.DeepEqual(again, order) || contents(t, f.p) != before {
			t.Fatal("the same request again", err)
		}
		open("1 " + work.CorrectionOrdered)
		corrected(true)

		switch how {
		case "met", "unresolved":
			f.land(f.start(how, order.Revision).Attempt)
			_, err = f.s.RecordRecheck(project.Session{Home: f.p.Manager.Home, ID: "code-" + how}, work.Recheck{Decision: req.Decision, IntegratedVersion: "main-" + how, Result: how, ConditionEvidence: "read", AffectedBehavior: "none"})
			f.must(err)
			if how == "met" {
				open()
				// The later orders come after the acceptance, which names their link differently.
				_, err = f.s.Assess(f.coordinator, work.StageAssessment{StageRef: version.StageRef, IntegratedVersion: "main-met", Evidence: "shown"}, []string{"main-met", "main-T"})
				f.must(err)
			} else {
				open("1 " + work.CorrectionUnresolved)
			}
			corrected(true)
			// After its recheck a correction is not under way any more.
			_, err = f.s.IssueFix(f.coordinator, request(3, how+" again", 1, 2))
			f.must(err)
		case "withdrawn":
			f.start(how, order.Revision)
			f.must(f.s.End(f.coordinator, work.Ended{Ticket: how, Reason: "the wrong way"}, false))
			open("1 " + work.CorrectionWithdrawn)
			corrected(false)
			// One under way as the first of its order, and one in the Also of another.
			_, err = f.s.IssueFix(f.coordinator, request(3, "W3", 2))
			f.must(err)
			refused(request(1, "W1", 3), "finding 3 in Also is already under way: ticket W3")
			refused(request(1, "W1", 2), "finding 2 in Also is already under way: ticket W3")
		case "replaced":
			req = request(1, "again", 2, 3)
			open("1 " + work.CorrectionUnordered)
			corrected(false)
			_, err = f.s.IssueFix(f.coordinator, req)
			f.must(err)
			open("1 " + work.CorrectionOrdered)
		}
	}
}

// Protects: a correction of several findings is not recorded as less sensitive
// than one of them, wherever that stands in the request, nor as known when it is
// not; and an order recorded with the mark of the first alone can be repeated.
func TestCorrectionTakesTheMarkOfAllItsFindings(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 3))
	plan := f.plan(f.read, "read", "", "T", "U", "V")
	raw, err := f.p.Revision(plan)
	f.must(err)
	var marked work.ImplementationPlan
	f.must(json.Unmarshal([]byte(raw), &marked))
	yes, no := true, false
	marked.Previous, marked.Tickets[0].Sensitive, marked.Tickets[1].Sensitive = plan, &no, &yes
	again, err := f.s.RecordPlan(f.planner, marked)
	f.must(err)
	f.land(f.start("T", f.order(again.Revision, "T")).Attempt)
	f.start("U", f.order(again.Revision, "U"))
	f.start("V", f.order(again.Revision, "V"))

	const isNot, is, unmarked, none = "T", "U", "V", ""
	cases := []struct {
		from []string // the first is the one it is ordered for
		want *bool
		old  string // the mark that only the first would have given, as recorded
	}{
		{[]string{is, isNot}, &yes, ""},
		{[]string{is, none}, &yes, ""},
		{[]string{isNot, is}, &yes, `"Sensitive":false,`},
		{[]string{none, is}, &yes, ``},
		{[]string{unmarked, is}, &yes, ``},
		{[]string{isNot, none, is}, &yes, `"Sensitive":false,`},
		{[]string{isNot, isNot}, &no, ""},
		{[]string{isNot, isNot, isNot}, &no, ""},
		{[]string{isNot, none}, nil, ""},
		{[]string{isNot, unmarked}, nil, ""},
		{[]string{none, isNot}, nil, ""},
		{[]string{unmarked, isNot}, nil, ""},
		{[]string{none, unmarked}, nil, ""},
	}
	var findings []work.Finding
	for _, c := range cases {
		for _, ticket := range c.from {
			findings = append(findings, work.Finding{Condition: "c", Evidence: "e", Consequence: "q", FromTicket: ticket})
		}
	}
	job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "read", Revision: f.read.Output}, IntegratedVersion: "main-T"}, Key: "k", Assignment: "look"}, []string{"main-T"})
	f.must(err)
	report := f.report(job, "code", findings...)
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()

	number := 1
	for i, c := range cases {
		d, err := f.s.DecideFinding(f.coordinator, work.FindingDecision{FindingRef: work.FindingRef{Report: report, Number: number}, Disposition: "correct", Reason: "r", ClosingCondition: "fixed"})
		f.must(err)
		req := work.FixRequest{Decision: d.Revision, Ticket: fmt.Sprintf("F%d", i), Title: "Fix", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
		for n := range c.from[1:] {
			req.Also = append(req.Also, number+1+n)
		}
		number += len(c.from)
		issue := func(want *bool) {
			t.Helper()
			o, err := f.s.IssueFix(f.coordinator, req)
			f.must(err)
			if !reflect.DeepEqual(o.Sensitive, want) {
				t.Fatalf("%q: another mark: %+v", c.from, o)
			}
		}
		repeat := func(want *bool) {
			t.Helper()
			before := contents(t, f.p)
			issue(want)
			changed := req
			changed.Goal = "another"
			if _, err := f.s.IssueFix(f.coordinator, changed); !errors.Is(err, work.ErrChanged) {
				t.Fatal("a different request", err)
			}
			if contents(t, f.p) != before {
				t.Fatalf("%q: a repeat changed the records", c.from)
			}
		}
		issue(c.want)
		repeat(c.want)
		if c.from[0] == is || c.want != &yes {
			continue
		}
		// As the build before recorded it.
		r, err := db.Exec(`UPDATE tickets SET details=replace(details,'"Sensitive":true,',?) WHERE ticket=? AND details LIKE '%"Sensitive":true,%'`, c.old, req.Ticket)
		f.must(err)
		if n, err := r.RowsAffected(); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if c.old == "" {
			repeat(nil)
		} else {
			repeat(&no)
		}
	}
}
