package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func initialLock(dir, job string) string {
	return filepath.Join(dir, fmt.Sprintf("initial-%x.lock", sha256.Sum256([]byte(job))))
}

type InitialRecovery struct {
	work.Launch
	OwnerLive bool
	Activity  *sessions.Activity `json:",omitempty"`
	Problem   string             `json:",omitempty"`
}

func inspectInitial(dir, root string, l work.Launch) InitialRecovery {
	r := InitialRecovery{Launch: l}
	if l.NotStarted != "" {
		return r
	}
	live, err := ownerLive(initialLock(dir, l.Job))
	r.OwnerLive = live
	switch {
	case err != nil:
		r.Problem = err.Error()
	case live:
		// The owner may still be reading the first event.
	case l.Session == nil:
		r.Problem = "no confirmed session; investigate original launch before continuing"
	default:
		a, err := sessions.Inspect(*l.Session, root)
		r.Activity = &a
		if err != nil {
			r.Problem = err.Error()
		}
	}
	return r
}

// The architect works from the retained brief. The coordinator works from
// the project's charter and current work, not the architect's instructions.
func (r Runner) startInitial(entry work.Entry, job string, role sessions.Role, effort string) (sessions.Outcome, error) {
	return r.runRole(job, role, effort, nil, func(*work.Store, string) (roleInput, error) {
		if job == entry.CoordinatorJob {
			pair, err := r.Project.ReadSteering()
			if err != nil {
				return roleInput{}, err
			}
			data, err := json.Marshal(struct {
				Job, ArchitectureAssignmentRevision string
				CoordinatorAssignment               project.Steering
				Records                             project.Records
			}{job, entry.AssignmentRevision, pair, r.Project.Records})
			return roleInput{text: string(data), delivery: true}, err
		}
		text, err := r.Project.Revision(entry.AssignmentRevision)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(struct {
			Job, AssignmentRevision, Assignment string
			Records                             project.Records
		}{job, entry.AssignmentRevision, text, r.Project.Records})
		return roleInput{text: string(data)}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.ReserveInitial(entry, job, evidence)
	})
}

// Each proposal has exactly the common material and its own output location.
// A transport result alone says nothing about whether the proposal is usable.
func (r Runner) startProposal(actor project.Session, parent, key, ref string, role sessions.Role, effort string) (sessions.Outcome, error) {
	var c work.ProposalCall
	return r.runRole(ref, role, effort, nil, func(s *work.Store, evidence string) (roleInput, error) {
		var err error
		c, err = s.Proposal(actor, parent, key, ref)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(struct {
			work.ProposalInputs
			Destination string
		}{c.Inputs(), filepath.Join(evidence, "proposal.md")})
		return roleInput{text: string(data)}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) { return s.ReserveProposal(c, evidence) })
}

// The assignment is the designer's prompt. TakeDesign checks the release
// again at launch, including any inherited review.
func (r Runner) startDesign(revision, id, review string, role sessions.Role, effort string) (sessions.Outcome, error) {
	return r.runRole(work.DesignJob(review), role, effort, nil, func(s *work.Store, _ string) (roleInput, error) {
		input, err := s.DesignInput(revision, id, review)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(input)
		return roleInput{text: string(data)}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		_, reservation, err := s.TakeDesign(revision, id, review, evidence)
		return reservation, err
	})
}

// A review is an independent call, not a continuation of the worker or
// coordinator. Integration supplies the exact accepted mainline object.
func (r Runner) startReview(job work.ReviewJob, role sessions.Role, effort string, fetchPublished func(checkout, version string) error) (sessions.Outcome, error) {
	var checkout development.Workspace
	var call work.ReviewCall
	return r.runRole(job.Job, role, effort, nil, func(s *work.Store, evidence string) (roleInput, error) {
		var err error
		call, err = s.PrepareReview(job)
		if err != nil {
			return roleInput{}, err
		}
		if err = fetchPublished(r.Project.Workspace, job.IntegratedVersion); err != nil {
			return roleInput{}, err
		}
		checkout, err = development.ReviewCheckout(r.Project, evidence, job.IntegratedVersion)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(call.Input())
		return roleInput{text: string(data), directory: checkout.Root, delivery: true}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		head, err := checkout.Pin()
		if err != nil {
			return work.Reservation{}, err
		}
		if head != job.IntegratedVersion {
			return work.Reservation{}, work.ErrStale
		}
		return s.TakeReview(call, evidence)
	})
}

// The planner owns the session across jobs. A later assignment must not
// fall back to another fresh start when the original cannot be reached.
func (r Runner) startPlanner(request work.PlanningRequest, role sessions.Role, effort string) (sessions.Outcome, error) {
	return r.runPlanning(request, role, effort, nil)
}

func (r Runner) resumePlanner(request work.PlanningRequest, role sessions.Role, effort string, target work.PlannerTarget) (sessions.Outcome, error) {
	return r.runPlanning(request, role, effort, &target)
}

func (r Runner) runPlanning(request work.PlanningRequest, role sessions.Role, effort string, target *work.PlannerTarget) (sessions.Outcome, error) {
	var resume *project.Session
	if target != nil {
		resume = &target.Session
	}
	return r.runRole(work.Planner, role, effort, resume, func(s *work.Store, _ string) (roleInput, error) {
		if target != nil {
			if err := r.checkPlanner(s, *target); err != nil {
				return roleInput{}, err
			}
		}
		input, err := s.PlannerInput(request)
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(input)
		return roleInput{text: string(data)}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		if target != nil {
			return s.TakeNextPlanning(*target, request, evidence)
		}
		return s.TakeFirstPlanning(request, evidence)
	})
}

func (r Runner) checkPlanner(s *work.Store, target work.PlannerTarget) error {
	current, err := s.PlannerTarget()
	if err != nil {
		return err
	}
	if current != target {
		return work.ErrStale
	}
	return quietRole(target.Session, target.Evidence, r.Project.Workspace)
}

// A later request for executable detail keeps the same plan and planner.
// This is an internal transport, not an automatic replenishment policy.
func (r Runner) resumeForDetail(target work.PlannerTarget, need work.DetailNeed, role sessions.Role, effort string) (sessions.Outcome, error) {
	var call work.DetailCall
	return r.runRole(work.Planner, role, effort, &target.Session, func(s *work.Store, _ string) (roleInput, error) {
		if err := r.checkPlanner(s, target); err != nil {
			return roleInput{}, err
		}
		var err error
		call, err = s.PrepareDetailTurn(need)
		if err != nil {
			return roleInput{}, err
		}
		request, tickets := call.Input()
		data, err := json.Marshal(struct {
			work.DetailNeed
			Candidates []string
		}{request, tickets})
		return roleInput{text: string(data)}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.TakeDetailTurn(target, call, evidence)
	})
}

type roleResult struct {
	Issue   string
	Outcome sessions.Outcome
}

func quietRole(session project.Session, evidence, root string) error {
	data, err := os.ReadFile(filepath.Join(evidence, "result.json"))
	if err != nil {
		return err
	}
	var last roleResult
	if err = json.Unmarshal(data, &last); err != nil {
		return err
	}
	if last.Issue != "" || last.Outcome.Session != session || (last.Outcome.Status != "done" && last.Outcome.Status != "replied") {
		return errors.New("inspect previous role result before resuming")
	}
	activity, err := sessions.Inspect(session, root)
	if err != nil {
		return err
	}
	if activity.Busy || activity.UnfinishedTools != 0 || (activity.Status != "done" && activity.Status != "idle") {
		return errors.New("role activity unresolved")
	}
	return nil
}

type roleInput struct {
	text, directory string
	delivery        bool // coordinator operations and original-reviewer checkout
}

func (r Runner) runRole(job string, role sessions.Role, effort string, resume *project.Session, prepare func(*work.Store, string) (roleInput, error), reserve func(*work.Store, string) (work.Reservation, error)) (sessions.Outcome, error) {
	var out sessions.Outcome
	if !filepath.IsAbs(r.Home) || !filepath.IsAbs(r.Bin) || strings.TrimSpace(role.Model) == "" || strings.TrimSpace(effort) == "" || job == "" {
		return out, errors.New("role execution requires private paths, model, effort and job")
	}
	home, err := filepath.EvalSymlinks(r.Home)
	if err != nil {
		return out, err
	}
	r.Home = home
	dir, err := r.Project.Operations()
	if err != nil {
		return out, err
	}
	lock, err := lockJob(initialLock(dir, job), work.ErrReserved)
	if err != nil {
		return out, err
	}
	defer lock.Close()
	s, err := work.Open(r.Project)
	if err != nil {
		return out, err
	}
	defer func() {
		lock.Close()
		lookAgain(r.Project, s, out.Session)
		s.Close()
	}()
	evidence, err := os.MkdirTemp(dir, "execution-")
	if err != nil {
		return out, err
	}
	input, err := prepare(s, evidence)
	if err != nil {
		return out, err
	}
	if input.directory == "" {
		input.directory = r.Project.Workspace
	}
	// Keep intended settings even if the runner dies before receiving an ID.
	settings := struct{ Job, Home, Directory, Model, Effort string }{job, r.Home, input.directory, role.Model, effort}
	if err = saveJSON(evidence, "launch.json", settings); err != nil {
		return out, err
	}
	if strings.TrimSpace(input.text) == "" {
		return out, errors.New("empty job input")
	}
	task := input.text
	if role.Instruction != "" {
		task = role.Instruction + "\n\n" + task
	}
	if err = os.WriteFile(filepath.Join(evidence, "order.txt"), []byte(task), 0600); err != nil {
		return out, err
	}
	log, err := os.Create(filepath.Join(evidence, "stderr.log"))
	if err != nil {
		return out, err
	}
	defer log.Close()
	var reservation work.Reservation
	h := r.headless(role, effort, input.directory)
	if input.delivery {
		h.Env = append(h.Env, "GUI2_AUTHORITY="+r.Authority, "GUI2_QUEUE_STATE="+r.QueueState,
			"GUI2_GO_SDK="+r.SDK, "GUI2_GO_MODULES="+r.Modules)
	}
	h.Resume = resume
	out, err = h.Start(task, log, func() error {
		var e error
		reservation, e = reserve(s, evidence)
		return e
	}, func(ref project.Session) error {
		return errors.Join(s.AttachInitial(reservation, ref), remember(dir, initialLock(dir, job), h, ref))
	})
	var failed *sessions.StartFailure
	if errors.As(err, &failed) {
		err = errors.Join(err, s.NotStarted(reservation, failed.Error()))
	}
	result := roleResult{Outcome: out}
	if err != nil {
		result.Issue = err.Error()
	}
	return out, errors.Join(err, saveJSON(evidence, "result.json", result))
}
