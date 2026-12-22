package execution

import (
	"encoding/json"

	"gui2/internal/development"
	"gui2/internal/project"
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

// A return carries the manager's actual comparison. Both original roles
// keep their workspace and session; only the designer needs a slot.
func (r Runner) Revise(s *work.Store, decision, effort string) (sessions.Outcome, error) {
	c, err := s.DesignReturnTarget(decision)
	if err != nil {
		return sessions.Outcome{}, err
	}
	input := struct {
		Return     work.DesignReturn
		Comparison work.Comparison
	}{c.Return, c.Comparison}
	return r.returnTo(c.TurnTarget, designerRole(), effort, input, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.StartDesignReturn(c, evidence)
	})
}

func (r Runner) ReturnArchitecture(s *work.Store, decision, effort string) (sessions.Outcome, error) {
	c, err := s.ArchitectureReturn(decision)
	if err != nil {
		return sessions.Outcome{}, err
	}
	input := struct {
		Job, Previous, Decision string
		Comparison              work.Comparison
	}{c.Job, c.Revision, c.Request, c.Comparison}
	return r.returnTo(c.TurnTarget, architectRole(), effort, input, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.TakeArchitectureReturn(c, evidence)
	})
}

func (r Runner) returnTo(t work.TurnTarget, role sessions.Role, effort string, input any, reserve func(*work.Store, string) (work.Reservation, error)) (sessions.Outcome, error) {
	return r.runRole(t.Job, role, effort, &t.Session, func(*work.Store, string) (roleInput, error) {
		if err := quietRole(t.Session, t.Previous, r.Project.Workspace); err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(input)
		return roleInput{text: string(data)}, err
	}, reserve)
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
			return r.startReview(due.ReviewJob, reviewRole(due.Kind), effort, fetchPublished)
		}
	}
	return sessions.Outcome{}, work.ErrStale
}

func reviewRole(kind string) sessions.Role {
	if kind == work.CodeReview {
		return codeRole()
	}
	return qaRole()
}

type RecheckInput struct {
	Decision, IntegratedVersion, Checkout string
	Order                                 work.Order
}

// Both a still-active reviewer and a later turn see the same separate checkout.
func (r Runner) RecheckInput(s *work.Store, reviewer project.Session, decision string, fetchPublished func(string, string) error) (RecheckInput, error) {
	order, version, err := s.ReviewFix(reviewer, decision)
	if err != nil {
		return RecheckInput{}, err
	}
	if err = fetchPublished(r.Project.Workspace, version); err != nil {
		return RecheckInput{}, err
	}
	checkout, err := development.RecheckCheckout(r.Project, decision, version)
	if err != nil {
		return RecheckInput{}, err
	}
	return RecheckInput{decision, version, checkout.Root, order}, nil
}

// Resume in the original accepted checkout. The linked fix is an additional
// assignment, not a replacement of the reviewer's initial working directory.
func (r Runner) Recheck(s *work.Store, decision, effort string, fetchPublished func(string, string) error) (sessions.Outcome, error) {
	target, err := s.RecheckTarget(decision)
	if err != nil {
		return sessions.Outcome{}, err
	}
	root := development.ReviewRoot(target.Launch)
	return r.runRole(target.Job, reviewRole(target.ReviewKind()), effort, &target.Session, func(s *work.Store, _ string) (roleInput, error) {
		if err := quietRole(target.Session, target.Previous, root); err != nil {
			return roleInput{}, err
		}
		input, err := r.RecheckInput(s, target.Session, decision, fetchPublished)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(input)
		return roleInput{text: string(data), directory: root, delivery: true}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) { return s.TakeRecheck(target, evidence) })
}
