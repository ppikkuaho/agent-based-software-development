package work_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// stepwise is production with one released design of the stages a, b, which
// needs a, and c. Its planner owes the plan.
func stepwise(t *testing.T) (production, work.PlanningRequest) {
	return redesigned(t, work.FunctionalStage{Stage: "a", Criteria: "a works"}, work.FunctionalStage{Stage: "b", Criteria: "b works", Requires: []string{"a"}}, work.FunctionalStage{Stage: "c", Criteria: "c works"})
}

// redesigned is production in which the design of read was replaced by one with
// these stages. Its planner owes the plan.
func redesigned(t *testing.T, stages ...work.FunctionalStage) (production, work.PlanningRequest) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 9))
	f.plan(f.read, "read", "", "R")
	f.must(f.s.ReturnDesign(f.review(f.read, f.read.Release, "return")))
	raw, err := f.p.Revision(f.read.Output)
	f.must(err)
	var d work.FunctionalDesign
	f.must(json.Unmarshal([]byte(raw), &d))
	d.Stages = stages
	o, err := f.s.OfferFunctional(project.Session{Home: f.p.Manager.Home, ID: "designer"}, d)
	f.must(err)
	r := work.PlanningRequest{Job: o.PlanningJob, Output: o.Output}
	r.Release = f.review(r, "", "release")
	f.must(f.s.AssignPlanning(r))
	return f, r
}

// record plans tickets written as "ID stage".
func (f production) record(r work.PlanningRequest, previous string, tickets ...string) (string, error) {
	plan := work.ImplementationPlan{PlanningRequest: r, Previous: previous, Sequence: "any", Verification: "show"}
	for _, line := range tickets {
		id, stage, _ := strings.Cut(line, " ")
		plan.Tickets = append(plan.Tickets, work.PlannedTicket{Ticket: id, Stage: stage, Title: "Title " + id, Description: id, Size: "small"})
	}
	recorded, err := f.s.RecordPlan(f.planner, plan)
	return recorded.Revision, err
}

func (f production) accept(r work.PlanningRequest, stage string, tickets ...string) error {
	c := work.Coverage{Version: "tip", Publications: map[string]string{}}
	for _, id := range tickets {
		c.Publications[id] = "main-" + id
	}
	_, err := f.s.Assess(f.coordinator, work.StageAssessment{StageRef: work.StageRef{Stage: stage, Revision: r.Output}, IntegratedVersion: "tip", Evidence: "shown"}, c)
	return err
}

func (f production) ripe(want ...string) {
	f.t.Helper()
	var got []string
	for _, j := range judged(f.t, f.s, work.Assessable) {
		got = append(got, j.Subject)
	}
	if !slices.Equal(got, want) {
		f.t.Fatal("told as ready", got, "want", want)
	}
}

// A stage that is not planned yet must neither count as done nor send the
// planner back to an order that is right.
func TestPlanInSteps(t *testing.T) {
	f, r := stepwise(t)
	if _, err := f.record(r, ""); err == nil {
		t.Fatal("a plan without a ticket")
	}
	one, err := f.record(r, "", "B b")
	f.must(err)
	b := f.order(one, "B")
	f.ripe()
	// gui2 assess asks for the stage first.
	_, unseen := work.Stage(f.p, "a", r.Output)
	for _, err := range []error{unseen, f.accept(r, "a")} {
		if err == nil || !strings.Contains(err.Error(), "nothing of stage a is on main") {
			t.Fatal("a stage without a ticket:", err)
		}
	}
	f.waits("B", b, work.Unclear, "", work.ErrDependency)
	if o := ask(t, f.p, (*work.Store).Orders).Orders; !strings.Contains(o[0].Detail, "stage a has no ticket yet") {
		t.Fatal(o)
	}
	ready, err := f.s.Ready(nil)
	f.must(err)
	if d, err := f.s.Demand(ready, 4); err != nil || d != nil || len(ready.Ready)+len(ready.Stale) != 0 {
		t.Fatal("started too early, or asked for again", ready, d, err)
	}
	// The first one missing is named in the order of the plan.
	two, err := f.record(r, one, "Z a", "A a", "B b")
	f.must(err)
	f.waits("B", b, work.NeedsTicket, "Title Z", work.ErrDependency)
	z, a := f.start("Z", f.order(two, "Z")), f.start("A", f.order(two, "A"))
	// Left out again, what has started still counts for its stage.
	_, err = f.record(r, two, "B b")
	f.must(err)
	f.land(z.Attempt)
	f.ripe()
	f.waits("B", b, work.NeedsTicket, "Title A", work.ErrDependency)
	if err = f.accept(r, "a", "Z"); err == nil {
		t.Fatal("accepted with work under way")
	}
	f.land(a.Attempt)
	f.ripe("a")
	f.start("B", b)
	f.must(f.accept(r, "a", "Z", "A"))
}

// The other design has a stage edit too, which needs read. That is not the edit
// that read needs, so the two do not wait for each other.
func TestStageLeftOutIsNotItsNamesake(t *testing.T) {
	f, r := redesigned(t, work.FunctionalStage{Stage: "edit", Criteria: "edits"}, work.FunctionalStage{Stage: "read", Criteria: "reads", Requires: []string{"edit"}})
	one, err := f.record(r, "", "B read")
	f.must(err)
	f.must(f.s.AssignPlanning(f.edit))
	other, err := f.record(f.edit, "", "X edit")
	f.must(err)
	b := f.order(one, "B")
	f.order(other, "X", work.StageRef{Stage: "read", Revision: r.Output})
	f.waits("B", b, work.Unclear, "", work.ErrDependency)
	_, err = f.record(r, one, "A edit", "B read")
	f.must(err)
	f.waits("B", b, work.NeedsTicket, "Title A", work.ErrDependency)
}

// Whether a stage is good enough without a withdrawn ticket is for the
// coordinator to judge, but it is not told that everything planned is on main.
func TestStageIsAcceptedWithAWithdrawnTicket(t *testing.T) {
	f, r := stepwise(t)
	one, err := f.record(r, "", "good c", "wrong c", "last c")
	f.must(err)
	f.land(f.start("good", f.order(one, "good")).Attempt)
	f.start("wrong", f.order(one, "wrong"))
	f.must(f.s.End(f.coordinator, work.Ended{Ticket: "wrong", Reason: "not needed"}, false))
	if err = f.accept(r, "c", "good"); !errors.Is(err, work.ErrDependency) {
		t.Fatal("accepted without a planned ticket", err)
	}
	last := f.start("last", f.order(one, "last"))
	if err = f.accept(r, "c", "good"); err == nil {
		t.Fatal("accepted with work under way")
	}
	f.land(last.Attempt)
	f.ripe()
	if s := f.stage(r, "c"); s.State != work.InWork {
		t.Fatal("the page says", s.State)
	}
	f.must(f.accept(r, "c", "good", "last"))

	if _, err = f.record(r, one, "good a"); err == nil || !strings.Contains(err.Error(), "good") {
		t.Fatal("a name used for another stage", err)
	}
	if _, err = f.record(r, one, "good c", "more c"); err == nil || !strings.Contains(err.Error(), "more") {
		t.Fatal("new work for an accepted stage", err)
	}

	job, err := f.s.RequestCode(f.p.Manager, work.CodeRequest{StageVersion: work.StageVersion{StageRef: work.StageRef{Stage: "c", Revision: r.Output}, IntegratedVersion: "before"}, Key: "k", Assignment: "look"}, []string{"before"})
	f.must(err)
	call, err := f.s.PrepareReview(job, []string{"before"})
	f.must(err)
	if len(call.Input().Tickets) != 0 {
		t.Fatal(call.Input().Tickets)
	}
	_, err = f.s.TakeReview(call, t.TempDir())
	f.must(err)
}
