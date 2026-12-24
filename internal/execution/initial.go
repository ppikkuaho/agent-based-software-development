package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func initialLock(dir, job string) string {
	return filepath.Join(dir, fmt.Sprintf("initial-%x.lock", sha256.Sum256([]byte(job))))
}

// firstTurn is what each role starts with: its settings, its input and its
// claim, which checks that the start is still due. Between the role's
// instruction and the input stands the command that ends the work.
func (r Runner) firstTurn(f work.FirstStart) (sessions.Outcome, error) {
	entry := func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.ReserveInitial(f.Job, evidence)
	}
	role := func(name string) sessions.Role {
		set := r.role(name, guidance[name])
		if end := ending(work.Owed{Kind: f.Kind}, r.Project.Workspace); end != "" {
			set.Instruction += "\n\n" + end
		}
		return set
	}
	switch f.Kind {
	case work.Coordinator:
		// It works from the project's charter and current work, not from the
		// architect's instructions.
		return r.runRole(f.Job, role("coordinator"), func(*work.Store, string) (any, string, error) {
			pair, err := r.Project.ReadSteering()
			return struct {
				Job, ArchitectureAssignmentRevision string
				CoordinatorAssignment               project.Steering
				Records                             project.Records
			}{f.Job, f.Entry.AssignmentRevision, pair, r.Project.Records}, r.Project.Workspace, err
		}, entry)
	case work.Architecture, work.TestEngineer:
		name := "architect"
		if f.Kind == work.TestEngineer {
			name = f.Kind
		}
		return r.runRole(f.Job, role(name), func(*work.Store, string) (any, string, error) {
			text, err := r.Project.Revision(f.Entry.AssignmentRevision)
			return struct {
				Job, AssignmentRevision, Assignment string
				Records                             project.Records
			}{f.Job, f.Entry.AssignmentRevision, text, r.Project.Records}, r.Project.Workspace, err
		}, entry)
	case work.Design:
		return r.runRole(f.Job, role("designer"), func(s *work.Store, _ string) (any, string, error) {
			input, err := s.DesignInput(f.Revision, f.Assignment, f.Release)
			return input, r.Project.Workspace, err
		}, func(s *work.Store, evidence string) (work.Reservation, error) {
			_, reservation, err := s.TakeDesign(f.Revision, f.Assignment, f.Release, evidence)
			return reservation, err
		})
	case work.Planning:
		return r.runRole(f.Job, role("planner"), func(s *work.Store, _ string) (any, string, error) {
			input, err := s.PlannerInput(f.Planning)
			return input, r.Project.Workspace, err
		}, func(s *work.Store, evidence string) (work.Reservation, error) {
			return s.TakeFirstPlanning(f.Job, f.Planning, evidence)
		})
	case work.FunctionalQA:
		return r.startReview(f.Review, role("qa"))
	case work.CodeReview:
		return r.startReview(f.Review, role("code"))
	}
	return sessions.Outcome{}, fmt.Errorf("no role for %s", f.Kind)
}

// Each proposal has exactly the common material and its own output location.
// A transport result alone says nothing about whether the proposal is usable.
func (r Runner) startProposal(actor project.Session, parent, key, ref string, role sessions.Role) (sessions.Outcome, error) {
	var c work.ProposalCall
	return r.runRole(ref, role, func(s *work.Store, evidence string) (any, string, error) {
		var err error
		c, err = s.Proposal(actor, parent, key, ref)
		return struct {
			work.ProposalInputs
			Destination string
		}{c.Inputs(), filepath.Join(evidence, "proposal.md")}, r.Project.Workspace, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) { return s.ReserveProposal(c, evidence) })
}

// A review is an independent call, not a continuation of the worker or
// coordinator. Merging supplies the exact accepted mainline object.
func (r Runner) startReview(job work.ReviewJob, role sessions.Role) (sessions.Outcome, error) {
	var checkout development.Workspace
	var call work.ReviewCall
	return r.runRole(job.Job, role, func(s *work.Store, evidence string) (any, string, error) {
		mainline, err := r.Main.Published(job.IntegratedVersion)
		if err != nil {
			return nil, "", err
		}
		if call, err = s.PrepareReview(job, mainline); err != nil {
			return nil, "", err
		}
		checkout, err = development.ReviewCheckout(r.Project, evidence, job.IntegratedVersion)
		return struct {
			work.ReviewInput
			MergeCheck merging.MergeCheck
		}{call.Input(), r.Main.MergeCheck(s, job.IntegratedVersion)}, checkout.Root, err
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

// Job runs the first turn of a role, from its claim to its end. Work decides
// whether it is still due.
func (r Runner) Job(job string) error {
	s, err := work.Open(r.Project)
	if err != nil {
		return err
	}
	defer s.Close()
	var out sessions.Outcome
	due, err := s.FirstStarts()
	if i := slices.IndexFunc(due, func(f work.FirstStart) bool { return f.Job == job }); i >= 0 {
		out, err = r.firstTurn(due[i])
	} else if err == nil {
		err = work.ErrStale
	}
	if err != nil && out.Session.ID == "" {
		if work.Refused(err) {
			return refused("job "+job, err)
		}
		return errors.Join(err, r.tellCoordinator(s, unstarted(job, err), notStarted("Job "+job, err)))
	}
	Continue(r.Project)
	return err
}

type roleResult struct {
	Issue   string
	Outcome sessions.Outcome
}

// runRole gives a new agent what prepare returns, as JSON, in that directory.
func (r Runner) runRole(job string, role sessions.Role, prepare func(*work.Store, string) (any, string, error), reserve func(*work.Store, string) (work.Reservation, error)) (sessions.Outcome, error) {
	var out sessions.Outcome
	if !filepath.IsAbs(r.Home) || !filepath.IsAbs(r.Bin) || strings.TrimSpace(role.Model) == "" || role.Effort == "" || job == "" {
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
	if err = work.CheckRole(dir, role.Name, role.Model); err != nil {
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
	input, directory, err := prepare(s, evidence)
	if err != nil {
		os.Remove(evidence) // Only if it is empty. This can repeat every minute.
		return out, err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return out, err
	}
	// Keep intended settings even if the runner dies before receiving an ID.
	settings := struct{ Job, Home, Directory, Model, Effort string }{job, r.Home, directory, role.Model, role.Effort}
	if err = saveJSON(evidence, "launch.json", settings); err != nil {
		return out, err
	}
	task := string(data)
	if role.Instruction != "" {
		task = role.Instruction + "\n\n" + task
	}
	if role.Name == "code" {
		task += inFull(development.Workspace{Root: directory, Base: "HEAD"}, "docs/principles.md")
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
	h := r.headless(role, directory, initialLock(dir, job))
	h.Held = lock
	out, err = start(h, task, log, func() error {
		var e error
		reservation, e = reserve(s, evidence)
		return e
	}, func(ref project.Session) error {
		return errors.Join(s.AttachInitial(reservation, ref), remember(dir, initialLock(dir, job), role.Name, false, h, ref))
	})
	var failed *sessions.StartFailure
	// The process has ended. The architect sees to a proposal that began.
	if errors.As(err, &failed) || out.ProcessStarted && out.Session.ID == "" && role.Name != "delegate" {
		err = errors.Join(err, s.NotStarted(reservation, err.Error()))
	}
	result := roleResult{Outcome: out}
	if err != nil {
		result.Issue = err.Error()
	}
	return out, errors.Join(err, saveJSON(evidence, "result.json", result))
}
