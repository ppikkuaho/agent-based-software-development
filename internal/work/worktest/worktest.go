// Package worktest puts a project into production for tests of any package.
package worktest

import (
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Offered is a first functional design that the manager has not reviewed yet.
type Offered struct {
	Architect, Designer project.Session
	Draft               work.ArchitectureDraft
	Architecture        work.ArchitectureOffer
	Design              work.FunctionalDesign
	Output              work.DesignReceipt
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Offer begins production and goes as far as the first functional design.
func Offer(t testing.TB, p project.Project, s *work.Store, stages ...work.FunctionalStage) Offered {
	t.Helper()
	o := Offered{Architect: project.Session{Home: p.Manager.Home, ID: "architect"}, Designer: project.Session{Home: p.Manager.Home, ID: "designer"}}
	brief, err := p.Retain("Preserve every line, including a final line without a newline. Example: a\nb")
	must(t, err)
	entry, err := s.Begin(p.Manager, work.Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(t, err)
	r, err := s.ReserveInitial(entry.ArchitectureJob, t.TempDir())
	must(t, err)
	must(t, s.AttachInitial(r, o.Architect))
	o.Draft = work.ArchitectureDraft{Job: entry.ArchitectureJob, Architecture: "read notes", Trace: "map", Rationale: "why", Assignments: []work.DesignAssignment{{ID: "reader", Basis: "reader input"}}}
	o.Architecture, err = s.OfferDraft(o.Architect, o.Draft)
	must(t, err)
	review, err := s.ReviewComparison(p.Manager, work.Comparison{Revision: o.Architecture.Revision, Assignment: "reader", Decision: "release", Reason: "matches", Evidence: "checked reader"})
	must(t, err)
	_, r, err = s.TakeDesign(o.Architecture.Revision, "reader", review.Ref, t.TempDir())
	must(t, err)
	must(t, s.AttachInitial(r, o.Designer))
	o.Design = work.FunctionalDesign{Review: review.Ref, Design: "reader design", Trace: "map", Planning: "plan reading", Stages: stages}
	o.Output, err = s.OfferFunctional(o.Designer, o.Design)
	must(t, err)
	return o
}

// Another adds a further functional design and releases it for planning.
func (o *Offered) Another(t testing.TB, p project.Project, s *work.Store, id string, stages ...work.FunctionalStage) work.PlanningRequest {
	t.Helper()
	o.Draft.Previous = o.Architecture.Revision
	o.Draft.Assignments = append(o.Draft.Assignments, work.DesignAssignment{ID: id, Basis: id + " input"})
	var err error
	o.Architecture, err = s.OfferDraft(o.Architect, o.Draft)
	must(t, err)
	review, err := s.ReviewComparison(p.Manager, work.Comparison{Revision: o.Architecture.Revision, Assignment: id, Decision: "release", Reason: "matches", Evidence: "checked " + id})
	must(t, err)
	_, r, err := s.TakeDesign(o.Architecture.Revision, id, review.Ref, t.TempDir())
	must(t, err)
	designer := project.Session{Home: p.Manager.Home, ID: "designer of " + id}
	must(t, s.AttachInitial(r, designer))
	output, err := s.OfferFunctional(designer, work.FunctionalDesign{Review: review.Ref, Design: id + " design", Trace: "map", Planning: "plan " + id, Stages: stages})
	must(t, err)
	return Released(t, p, s, output)
}

// Released releases a functional design for planning.
func Released(t testing.TB, p project.Project, s *work.Store, output work.DesignReceipt) work.PlanningRequest {
	t.Helper()
	r, err := s.ReviewPlanning(p.Manager, work.Comparison{Revision: output.Output, Assignment: output.PlanningJob, Decision: "release", Reason: "matches", Evidence: "private comparison"})
	must(t, err)
	return work.PlanningRequest{Job: output.PlanningJob, Output: output.Output, Release: r.Ref}
}

// Plan starts the planner with this job, whose conversation has the same name,
// for this design.
func Plan(t testing.TB, p project.Project, s *work.Store, job string, design work.PlanningRequest) project.Session {
	t.Helper()
	launch, err := s.TakeFirstPlanning(job, design, t.TempDir())
	must(t, err)
	planner := project.Session{Home: p.Manager.Home, ID: job}
	must(t, s.AttachInitial(launch, planner))
	return planner
}

// Land puts the attempt's commit on main, as version main.
func Land(t testing.TB, s *work.Store, a work.Attempt, main string) {
	t.Helper()
	m, err := s.Submit(work.Merge{Attempt: a, Who: "worker", Revision: "commit-" + a.Ticket, Files: "notes"})
	must(t, err)
	must(t, s.NoteJoined(*m, main))
	must(t, s.RecordMerge(*m, work.MergeAnswer{Outcome: work.Merged, Commit: m.Revision, Main: main}, "base", "evidence"))
}

// Production begins production with that many implementers and a planner. What
// it returns orders a ticket without a design, the simplest work there is.
func Production(t testing.TB, p project.Project, s *work.Store, slots int) func(ticket string) (revision string) {
	t.Helper()
	o := Offer(t, p, s, work.FunctionalStage{Stage: "read", Criteria: "preserve lines"})
	planner := Plan(t, p, s, work.Planner, Released(t, p, s, o.Output))
	must(t, s.SetAllowance(p.Manager, "fixture", slots))
	return func(ticket string) string {
		t.Helper()
		d, err := s.Detail(planner, work.TicketDetail{Ticket: ticket, Title: "change " + ticket, Reason: "fault", Goal: "fix", Boundaries: "scope", Sources: "source", Acceptance: "criteria", Verification: "verify"})
		must(t, err)
		return d.Revision
	}
}
