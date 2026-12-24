package work_test

import (
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// small is a design with the small stages a and b and the stage c, each with a
// ticket of its own on main.
func small(t *testing.T) (production, work.PlanningRequest) {
	f, r := redesigned(t, work.FunctionalStage{Stage: "a", Criteria: "a works", Small: true}, work.FunctionalStage{Stage: "b", Criteria: "b works", Small: true}, work.FunctionalStage{Stage: "c", Criteria: "c works"})
	plan, err := f.record(r, "", "A a", "B b", "C c")
	f.must(err)
	for _, id := range []string{"A", "B", "C"} {
		f.land(f.start(id, f.order(plan, id)).Attempt)
	}
	return f, r
}

// qa says for which stages a QA can start.
func (f production) qa(want ...string) []work.FirstStart {
	f.t.Helper()
	due := starting(f.t, f.s, work.FunctionalQA)
	var got []string
	for _, d := range due {
		got = append(got, d.Review.Stage)
	}
	if !slices.Equal(got, want) {
		f.t.Fatal("QA starts for", got, "want", want)
	}
	return due
}

func (f production) open(r work.PlanningRequest, stage string) (qa bool) {
	f.t.Helper()
	return slices.ContainsFunc(f.stage(r, stage).Open, func(o work.OpenMatter) bool { return o.Kind == work.OpenReview && o.Name == work.FunctionalQA })
}

// qaAfter checks what the manager is told that the QA of an accepted stage waits for.
func (f production) qaAfter(stage string, want ...string) {
	f.t.Helper()
	for _, j := range judged(f.t, f.s, work.Accepted) {
		if j.Subject == stage && slices.Equal(j.ToCome, want) {
			return
		}
	}
	f.t.Fatal("not told that the QA of", stage, "waits for", want)
}

// Protects: small stages are tried together, once, and none of them counts as
// closed before that, and the manager is not told of a QA that has yet to wait. The tests of the reviews know only a QA for each stage.
func TestSmallStagesShareOneQA(t *testing.T) {
	f, r := small(t)
	f.must(f.accept(r, "a", "A"))
	f.qa()
	f.qaAfter("a", "b")
	if len(starting(t, f.s, work.CodeReview)) != 1 || !f.open(r, "a") {
		t.Fatal("the code review waits too, or nothing says that the QA is to come")
	}
	inv, err := work.Inspect(f.p)
	f.must(err)
	for _, v := range inv.Reviews {
		if v.Kind == work.FunctionalQA {
			if _, err := f.s.PrepareReview(v.ReviewJob, []string{"tip"}); !errors.Is(err, work.ErrStale) || !slices.Equal(v.ToCome, []string{"b"}) {
				t.Fatal("started too early", v, err)
			}
		}
	}
	f.must(f.accept(r, "c", "C"))
	f.qa("c")
	f.must(f.accept(r, "b", "B"))
	job := f.qa("b", "c")[0].Review
	f.qaAfter("b")
	f.qaAfter("c")

	call, err := f.s.PrepareReview(job, []string{"tip", "main-A", "main-B", "main-C"})
	f.must(err)
	if in := call.Input(); in.Criteria != "a: a works\nb: b works" || !slices.Equal(in.Tickets, []string{"A", "B"}) {
		t.Fatal(in.Criteria, in.Tickets)
	}
	launch, err := f.s.TakeReview(call, t.TempDir())
	f.must(err)
	qa := project.Session{Home: f.p.Manager.Home, ID: "qa"}
	f.must(f.s.AttachInitial(launch, qa))
	f.qa("c")
	if !f.open(r, "a") || !f.open(r, "b") {
		t.Fatal("closed before the report")
	}
	report := work.ReviewReport{ReviewJob: job, Findings: []work.Finding{{Condition: "c", Evidence: "e", Consequence: "q", FromTicket: "C"}}}
	if _, err = f.s.RecordReview(qa, report); err == nil {
		t.Fatal("a ticket of a stage that it does not cover")
	}
	report.Findings[0].FromTicket = "A"
	_, err = f.s.RecordReview(qa, report)
	f.must(err)
	findings, err := f.s.OpenFindings()
	f.must(err)
	if f.open(r, "a") || f.open(r, "b") || !f.open(r, "c") || len(findings) != 1 || findings[0].Stage.Stage != "b" {
		t.Fatal("the report does not count for both, or its finding is elsewhere", findings)
	}
}

// Protects: what was accepted of a design that is given back still gets its QA.
// It would wait for ever for stages that nobody will accept. A hold gives
// nothing back, so it does not split the QA.
func TestSmallStagesOfAReplacedDesign(t *testing.T) {
	f, r := small(t)
	f.must(f.accept(r, "a", "A"))
	f.qa()
	f.must(f.s.ReturnDesign(f.review(r, r.Release, "return")))
	job := f.qa("a")[0].Review
	f.report(job, "qa")
	f.qa()
	if f.open(r, "a") {
		t.Fatal("the report does not count")
	}

	f, r = small(t)
	f.must(f.accept(r, "a", "A"))
	inv, err := work.Inspect(f.p)
	f.must(err)
	last := inv.Architecture.Reviews["reader"]
	for _, decision := range []string{"hold", "release"} {
		last, err = f.s.ReviewComparison(f.p.Manager, work.Comparison{Revision: inv.Architecture.Offer.Revision, Assignment: "reader", Previous: last.Ref, Decision: decision, Reason: decision, Evidence: "checked"})
		f.must(err)
		f.qa()
	}
	f.must(f.accept(r, "b", "B"))
	call, err := f.s.PrepareReview(f.qa("b")[0].Review, []string{"tip", "main-A", "main-B", "main-C"})
	f.must(err)
	if got := call.Input().Criteria; got != "a: a works\nb: b works" {
		t.Fatal("not one QA for both:", got)
	}
}
