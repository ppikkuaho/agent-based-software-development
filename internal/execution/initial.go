package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

// startInitial runs one fresh job, not the pair in sequence. It is internal
// until approved role material and the reviewed input are available. An
// outcome is transport evidence, not the role's professional sign-out.
func (r Runner) startInitial(entry work.Entry, job string, role sessions.Role, effort, input string) (sessions.Outcome, error) {
	return r.startFresh(job, role, effort, func(*work.Store, string) (string, error) { return input, nil }, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.ReserveInitial(entry, job, evidence)
	})
}

// Each proposal has exactly the common material and its own output location.
// A transport result alone says nothing about whether the proposal is usable.
func (r Runner) startProposal(actor project.Session, parent, key, ref string, role sessions.Role, effort string) (sessions.Outcome, error) {
	var c work.ProposalCall
	return r.startFresh(ref, role, effort, func(s *work.Store, evidence string) (string, error) {
		var err error
		c, err = s.Proposal(actor, parent, key, ref)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(struct {
			work.ProposalInputs
			Destination string
		}{c.Inputs(), filepath.Join(evidence, "proposal.md")})
		return string(data), err
	}, func(s *work.Store, evidence string) (work.Reservation, error) { return s.ReserveProposal(c, evidence) })
}

// Like the other first starts, this stays internal until the role is approved.
func (r Runner) startDesign(revision, id, review string, role sessions.Role, effort string) (sessions.Outcome, error) {
	return r.startFresh(work.DesignJob(review), role, effort, func(s *work.Store, _ string) (string, error) {
		input, err := s.DesignInput(revision, id, review)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(input)
		return string(data), err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		_, reservation, err := s.TakeDesign(revision, id, review, evidence)
		return reservation, err
	})
}

// The planner owns the session across jobs. A later assignment must not
// fall back to another fresh start when the original cannot be reached.
func (r Runner) startPlanner(request work.PlanningRequest, role sessions.Role, effort string) (sessions.Outcome, error) {
	return r.startFresh(work.Planner, role, effort, func(s *work.Store, _ string) (string, error) {
		input, err := s.PlannerInput(request)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(input)
		return string(data), err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.TakeFirstPlanning(request, evidence)
	})
}

func (r Runner) startFresh(job string, role sessions.Role, effort string, prepare func(*work.Store, string) (string, error), reserve func(*work.Store, string) (work.Reservation, error)) (sessions.Outcome, error) {
	var out sessions.Outcome
	if !filepath.IsAbs(r.Home) || !filepath.IsAbs(r.Bin) || strings.TrimSpace(role.Model) == "" || strings.TrimSpace(role.Instruction) == "" || strings.TrimSpace(effort) == "" || job == "" {
		return out, errors.New("initial job requires private paths, role, settings and input")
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
	defer s.Close()
	evidence, err := os.MkdirTemp(dir, "execution-")
	if err != nil {
		return out, err
	}
	// Keep intended settings even if the runner dies before receiving an ID.
	settings := struct{ Job, Home, Directory, Model, Effort string }{job, r.Home, r.Project.Workspace, role.Model, effort}
	if err = saveJSON(evidence, "launch.json", settings); err != nil {
		return out, err
	}
	input, err := prepare(s, evidence)
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(input) == "" {
		return out, errors.New("empty job input")
	}
	task := role.Instruction + "\n\n" + input
	if err = os.WriteFile(filepath.Join(evidence, "order.txt"), []byte(task), 0600); err != nil {
		return out, err
	}
	log, err := os.Create(filepath.Join(evidence, "stderr.log"))
	if err != nil {
		return out, err
	}
	defer log.Close()
	var reservation work.Reservation
	h := r.headless(role, effort, r.Project.Workspace)
	out, err = h.Start(task, log, func() error {
		var e error
		reservation, e = reserve(s, evidence)
		return e
	}, func(ref project.Session) error {
		return s.AttachInitial(reservation, ref)
	})
	var failed *sessions.StartFailure
	if errors.As(err, &failed) {
		err = errors.Join(err, s.NotStarted(reservation, failed.Error()))
	}
	result := struct {
		Issue   string
		Outcome sessions.Outcome
	}{Outcome: out}
	if err != nil {
		result.Issue = err.Error()
	}
	return out, errors.Join(err, saveJSON(evidence, "result.json", result))
}
