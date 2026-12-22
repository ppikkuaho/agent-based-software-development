package execution

import (
	"encoding/json"
	"errors"
	"fmt"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

type InitialEffort struct{ ArchitectEffort, CoordinatorEffort string }
type InitialJobs struct {
	work.Entry
	InitialEffort
}

func architectRole() sessions.Role   { return sessions.Role{Model: "gpt-6.3-astra"} }
func coordinatorRole() sessions.Role { return sessions.Role{Model: "gpt-6.3-astra"} }

// Each responsibility survives independently. The launch reservation, not
// this snapshot or a previous process exit, decides competing starts.
func (r Runner) StartInitialJobs(j InitialJobs) error {
	inv, err := work.Inspect(r.Project)
	if err != nil {
		return err
	}
	if inv.Entry == nil || *inv.Entry != j.Entry {
		return work.ErrAuthority
	}
	start := func(job string, role sessions.Role, effort string) error {
		for _, l := range inv.Launches {
			if l.Job == job && l.NotStarted == "" {
				return nil
			}
		}
		_, err := r.startInitial(j.Entry, job, role, effort)
		if err != nil {
			return fmt.Errorf("%s: %w", job, err)
		}
		return nil
	}
	coord := make(chan error, 1)
	go func() { coord <- start(j.CoordinatorJob, coordinatorRole(), j.CoordinatorEffort) }()
	arch := start(j.ArchitectureJob, architectRole(), j.ArchitectEffort)
	return errors.Join(arch, <-coord)
}

// The manager explicitly submits a particular operational assignment. No
// contact, process exit or change in project state schedules a turn.
func (r Runner) Coordinate(s *work.Store, manager project.Session, key, revision, effort string) (sessions.Outcome, error) {
	t, err := s.CoordinatorTarget(manager, key)
	if err != nil {
		return sessions.Outcome{}, err
	}
	return r.runRole(t.Job, coordinatorRole(), effort, &t.Session, func(*work.Store, string) (roleInput, error) {
		if err := quietRole(t.Session, t.Previous, r.Project.Workspace); err != nil {
			return roleInput{}, err
		}
		text, err := r.Project.Revision(revision)
		if err != nil {
			return roleInput{}, err
		}
		message, err := sessions.Contact(manager, "Assignment", text, 0)
		if err != nil {
			return roleInput{}, err
		}
		assignment, err := message.To(t.Session)
		if err != nil {
			return roleInput{}, err
		}
		pair, err := r.Project.ReadSteering()
		if err != nil {
			return roleInput{}, err
		}
		data, err := json.Marshal(struct {
			Job, Key, AssignmentRevision string
			Assignment                   json.RawMessage
			CoordinatorAssignment        project.Steering
		}{t.Job, key, revision, assignment, pair})
		return roleInput{text: string(data), delivery: true}, err
	}, func(s *work.Store, evidence string) (work.Reservation, error) {
		return s.TakeCoordination(manager, t, revision, evidence)
	})
}
