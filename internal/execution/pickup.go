package execution

import (
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func designerRole() sessions.Role { return sessions.Role{Model: "gpt-6.3-astra"} }
func plannerRole() sessions.Role  { return sessions.Role{Model: "gpt-6.3-astra"} }
func qaRole() sessions.Role       { return sessions.Role{Model: "gpt-6.3-astra"} }
func codeRole() sessions.Role     { return sessions.Role{Model: "gpt-6.3-astra"} }

// Resolve the exact release, not a caller's copy of its contents. The normal
// launch operations recheck ownership, eligibility and pause before exec.
func (r Runner) Design(release, effort string) (sessions.Outcome, error) {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return sessions.Outcome{}, err
	}
	if a := inv.Architecture; a != nil {
		for id, review := range a.Reviews {
			if review.Ref == release {
				return r.startDesign(a.Offer.Revision, id, release, designerRole(), effort)
			}
		}
	}
	return sessions.Outcome{}, work.ErrStale
}

func (r Runner) Plan(s *work.Store, release, effort string) (sessions.Outcome, error) {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return sessions.Outcome{}, err
	}
	for _, h := range inv.ReleasedPlanning {
		if h.PlanningReview.Ref != release {
			continue
		}
		request := work.PlanningRequest{Job: h.PlanningJob, Output: h.Output, Release: release}
		if len(inv.PlannerAssignments) == 0 {
			return r.startPlanner(request, plannerRole(), effort)
		}
		target, err := s.PlannerTarget()
		if err != nil {
			return sessions.Outcome{}, err
		}
		return r.resumePlanner(request, plannerRole(), effort, target)
	}
	return sessions.Outcome{}, work.ErrStale
}

func (r Runner) Detail(s *work.Store, need work.DetailNeed, effort string) (sessions.Outcome, error) {
	target, err := s.PlannerTarget()
	if err != nil {
		return sessions.Outcome{}, err
	}
	return r.resumeForDetail(target, need, plannerRole(), effort)
}

func (r Runner) Review(job, effort string, fetchPublished func(string, string) error) (sessions.Outcome, error) {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return sessions.Outcome{}, err
	}
	for _, due := range inv.Reviews {
		if due.Job == job {
			if due.Reserved != "" {
				return sessions.Outcome{}, work.ErrReserved
			}
			role := qaRole()
			if due.Kind == work.CodeReview {
				role = codeRole()
			}
			return r.startReview(due.ReviewJob, role, effort, fetchPublished)
		}
	}
	return sessions.Outcome{}, work.ErrStale
}
