package work_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// sharing is a project with a planner for each of the designs a and b. The
// stage of a needs one of design c, which like d is released and not planned.
type sharing struct {
	production
	jobs       [2]string
	whose      map[string]string // the planner of each planning job
	a, b, c, d work.PlanningRequest
	planA      string
	planB      string
}

func share(t *testing.T, jobs [2]string) *sharing {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "test", filepath.Join(home, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := work.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	stage := func(name string, requires ...string) work.FunctionalStage {
		return work.FunctionalStage{Stage: name, Criteria: name, Requires: requires}
	}
	o := worktest.Offer(t, p, s, stage("a", "c"))
	f := &sharing{production: production{t: t, p: p, s: s}, jobs: jobs, whose: map[string]string{}}
	f.a = worktest.Released(t, p, s, o.Output)
	f.b = o.Another(t, p, s, "b", stage("b"))
	f.c, f.d = o.Another(t, p, s, "c", stage("c")), o.Another(t, p, s, "d", stage("d"))
	for i, design := range []work.PlanningRequest{f.a, f.b} {
		f.starts(jobs[i], design)
	}
	f.planA, f.planB = f.plan(f.a, "a", "", "A1", "A2", "A3"), f.plan(f.b, "b", "", "B1", "B2", "B3")
	f.must(s.SetAllowance(p.Manager, "fixture", 5))
	return f
}

func (f *sharing) session(job string) project.Session {
	return project.Session{Home: f.p.Manager.Home, ID: job}
}

func (f *sharing) starts(job string, design work.PlanningRequest) {
	f.t.Helper()
	worktest.Plan(f.t, f.p, f.s, job, design)
	f.whose[design.Job] = job
}

// plan and order are by the planner whose it is.
func (f *sharing) plan(r work.PlanningRequest, stage, previous string, tickets ...string) string {
	f.t.Helper()
	f.planner = f.session(f.whose[r.Job])
	return f.production.plan(r, stage, previous, tickets...)
}

func (f *sharing) order(plan, ticket string, stages ...work.StageRef) string {
	f.t.Helper()
	job, err := f.s.TicketPlanner(ticket)
	f.must(err)
	f.planner = f.session(job)
	return f.production.order(plan, ticket, stages...)
}

// look tells every request as Execution does and returns the planners who had
// not been told, "A" and "B".
func (f *sharing) look() string {
	f.t.Helper()
	due, err := f.s.Demands(work.Supply{})
	f.must(err)
	var told []string
	for _, d := range due {
		heard, err := f.s.Tell(d.Planner, d.Fact, "more")
		f.must(err)
		if heard {
			told = append(told, string("AB"[slices.Index(f.jobs[:], d.Planner.ID)]))
		}
	}
	slices.Sort(told)
	return strings.Join(told, "")
}

func (f *sharing) tells(want, when string) {
	f.t.Helper()
	if got := f.look(); got != want {
		f.t.Errorf("%s: asked %q, want %q", when, got, want)
	}
}

func (f *sharing) divides(when string, want ...string) {
	f.t.Helper()
	due, err := f.s.Demands(work.Supply{})
	f.must(err)
	var got []string
	for _, d := range due {
		got = append(got, fmt.Sprint(d.Planner.ID, " ", d.More, " ", d.Unordered))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

// orderA names the design of the stage that the tickets of A need.
func (f *sharing) orderA(ticket string) string {
	f.t.Helper()
	return f.order(f.planA, ticket, work.StageRef{Stage: "c", Revision: f.c.Output})
}

func (f *sharing) noMore(planner int, names ...string) {
	f.t.Helper()
	f.must(f.s.Exhausted(f.session(f.jobs[planner]), "waits", names...))
}

// Protects: every planner who can order is asked for its share, none for
// another's tickets, and none is woken by what another did. A planner that said
// it can prepare no more is asked again when one of the named things happened.
// If it is not, its tickets stand still and nobody notices.
func TestEachPlannerIsAskedForItsShare(t *testing.T) {
	for _, jobs := range [][2]string{{work.Planner, "planner-b"}, {"planner-a", work.Planner}} {
		a, b := jobs[0], jobs[1]
		run := func(name string, test func(f *sharing)) {
			t.Run(a+" and "+b+"/"+name, func(t *testing.T) { test(share(t, jobs)) })
		}
		run("division", func(f *sharing) {
			f.divides("both can order", a+" 3 [A1 A2 A3]", b+" 3 [B1 B2 B3]")
			f.noMore(0)
			f.divides("A can prepare no more", b+" 5 [B1 B2 B3]")
			f.noMore(1)
			f.divides("nobody can")
		})
		run("nothing to order", func(f *sharing) {
			for _, ticket := range []string{"A1", "A2", "A3"} {
				f.orderA(ticket)
			}
			f.divides("A has ordered all", b+" 5 [B1 B2 B3]")
		})
		run("owes a plan", func(f *sharing) {
			f.must(f.s.AssignPlanning(work.Planner, f.c)) // to `planner`
			i := slices.Index(jobs[:], work.Planner)
			f.divides("one owes a plan", []string{b + " 5 [B1 B2 B3]", a + " 5 [A1 A2 A3]"}[i])
		})

		// Each thing that A does, with B asked before and with B's word.
		for _, word := range []bool{false, true} {
			run(fmt.Sprint("others are left alone, after a word: ", word), func(f *sharing) {
				f.tells("AB", "at first")
				if word {
					f.noMore(1)
				}
				f.orderA("A1")
				f.tells("A", "an order of A")
				f.must(f.s.TakeBack(f.p.Manager, work.Ended{Ticket: "A1", Reason: "early"}))
				f.tells("A", "an order of A taken back")
				f.orderA("A2")
				f.look()
				f.plan(f.a, "a", f.planA, "A1", "A3", "A4") // A2 is left out, with its order.
				f.tells("A", "a changed plan of A")
				f.noMore(0)
				f.tells("", "the word of A")
			})
		}

		lapses := func(name, want string, names []string, happens func(f *sharing)) {
			run("lapse/"+name, func(f *sharing) {
				f.start("B1", f.order(f.planB, "B1"))
				f.start("B2", f.order(f.planB, "B2"))
				f.look()
				f.noMore(0, names...)
				f.noMore(1)
				f.tells("", "after both words")
				happens(f)
				f.tells(want, name)
				f.noMore(0)
				f.tells("", "after its next word")
			})
		}
		lapses("merge of a ticket of B", "A", []string{"B1"}, func(f *sharing) { f.land(work.Attempt{Ticket: "B1", Number: 1}) })
		lapses("withdrawal of a ticket of B", "A", []string{"B2"}, func(f *sharing) {
			f.must(f.s.End(f.p.Manager, work.Ended{Ticket: "B2", Reason: "wrong"}, false))
		})
		lapses("its own plan", "A", nil, func(f *sharing) { f.plan(f.a, "a", f.planA, "A1", "A2") })
		lapses("its own order", "A", nil, func(f *sharing) { f.orderA("A1") })
		lapses("a first plan with the stage it needs", "A", nil, func(f *sharing) {
			f.starts("planner-c", f.c)
			f.tells("", "before that plan")
			f.recordFor(f.c, "c", "C1")
		})
		lapses("a first plan without it", "", nil, func(f *sharing) {
			f.starts("planner-d", f.d)
			f.recordFor(f.d, "d", "D1")
		})
		lapses("release after a hold", "A", nil, func(f *sharing) {
			hold := f.review(f.a, f.a.Release, "hold")
			f.tells("", "during the hold")
			f.review(f.a, hold, "release")
		})
		lapses("release after a hold, B asked in between", "A", nil, func(f *sharing) {
			f.review(f.a, f.review(f.a, f.a.Release, "hold"), "release")
			f.plan(f.b, "b", f.planB, "B1", "B2", "B3", "B4")
			due, err := f.s.Demands(work.Supply{})
			f.must(err)
			for _, d := range due { // A is at work, so only B hears it.
				if d.Planner.ID == b {
					_, err = f.s.Tell(d.Planner, d.Fact, "more")
					f.must(err)
				}
			}
		})

		// What came between the request and the word, A may not have seen.
		run("a first plan before the word", func(f *sharing) {
			f.tells("AB", "at first")
			f.starts("planner-c", f.c)
			f.recordFor(f.c, "c", "C1")
			f.noMore(0)
			f.tells("A", "after its word")
		})
		// Another plan that links a ticket makes its order stale. Only A can
		// order it again.
		run("an order that another plan made stale", func(f *sharing) {
			f.orderA("A1")
			f.look()
			f.noMore(0)
			f.tells("", "after its word")
			_, err := f.s.RecordPlan(f.session(b), work.ImplementationPlan{PlanningRequest: f.b, Previous: f.planB, Sequence: "any", Verification: "show",
				Shared:  []work.SharedCoverage{{Stage: "b", Ticket: "A1", Plan: f.planA}},
				Tickets: []work.PlannedTicket{{Ticket: "B1", Stage: "b", Title: "B1", Description: "B1", Size: "small"}}})
			f.must(err)
			f.tells("AB", "after the link")
		})
	}
}

// recordFor records a first plan and orders its ticket, so that its planner
// has nothing to be asked for.
func (f *sharing) recordFor(r work.PlanningRequest, stage, ticket string) {
	f.t.Helper()
	f.order(f.plan(r, stage, "", ticket), ticket)
}
