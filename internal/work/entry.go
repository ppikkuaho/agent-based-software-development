package work

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gui2/internal/project"
)

// Production requires an explicit normal handoff. These are references to
// retained material, not the discussion, model instructions or a slot grant.
type Production struct {
	AssignmentRevision string
	VerificationRef    string
	AuthorizationRef   string
}

// Entry identifies the two responsibilities established together. These are
// project-local job IDs, not Freehand session IDs or evidence of a launch.
type Entry struct {
	Production
	Manager                                   project.Session
	CoordinatorJob, ArchitectureJob, Recorded string
}

const entrySchema = `
CREATE TABLE IF NOT EXISTS production_entry (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 assignment TEXT NOT NULL, verification TEXT NOT NULL, authorization TEXT NOT NULL,
 manager_home TEXT NOT NULL, manager_id TEXT NOT NULL,
 coordinator TEXT NOT NULL, architecture TEXT NOT NULL CHECK(architecture<>coordinator),
 recorded TEXT NOT NULL
);`

func entry(q queryer, manager project.Session) (*Entry, error) {
	var e Entry
	err := q.QueryRow(`SELECT assignment,verification,authorization,manager_home,manager_id,coordinator,architecture,recorded FROM production_entry`).Scan(
		&e.AssignmentRevision, &e.VerificationRef, &e.AuthorizationRef, &e.Manager.Home, &e.Manager.ID, &e.CoordinatorJob, &e.ArchitectureJob, &e.Recorded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if e.Manager != manager {
		return nil, ErrAuthority
	}
	return &e, nil
}

// Begin commits the normal handoff once. A replay returns the original job
// identities, even after a pause. A changed assignment needs review, not a
// second production start. No agent or external operation runs in this tx.
func (s *Store) Begin(manager project.Session, p Production) (Entry, error) {
	if manager != s.project.Manager || strings.TrimSpace(p.AuthorizationRef) == "" {
		return Entry{}, ErrAuthority
	}
	if strings.TrimSpace(p.AssignmentRevision) == "" || strings.TrimSpace(p.VerificationRef) == "" {
		return Entry{}, errors.New("reviewed assignment revision and verification reference required")
	}
	// Do not let a label stand in for the reviewed assignment. Read outside
	// the transaction, but honor a prior receipt even if the material was lost.
	_, assignmentErr := s.project.Revision(p.AssignmentRevision)
	var result Entry
	err := s.change(func(tx *sql.Tx) error {
		old, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if old != nil {
			if old.Production != p {
				return ErrChanged
			}
			result = *old
			return nil
		}
		var decision string
		var paused bool
		err = tx.QueryRow(`SELECT coalesce(decision,''),project_control.paused FROM project_control LEFT JOIN authority USING(singleton)`).Scan(&decision, &paused)
		if err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		if strings.TrimSpace(decision) == strings.TrimSpace(p.AuthorizationRef) {
			return ErrAuthority
		}
		if assignmentErr != nil {
			return fmt.Errorf("production assignment: %w", assignmentErr)
		}
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return err
		}
		result = Entry{Production: p, Manager: manager, CoordinatorJob: fmt.Sprintf("coordinator-%x", id), ArchitectureJob: fmt.Sprintf("architecture-%x", id), Recorded: now()}
		_, err = tx.Exec(`INSERT INTO production_entry(singleton,assignment,verification,authorization,manager_home,manager_id,coordinator,architecture,recorded) VALUES(1,?,?,?,?,?,?,?,?)`,
			p.AssignmentRevision, p.VerificationRef, p.AuthorizationRef, manager.Home, manager.ID, result.CoordinatorJob, result.ArchitectureJob, result.Recorded)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return result, nil
}

// A manager's later assignment uses the existing production entry. The
// request key identifies a handoff, not the potentially repeated text.
func (s *Store) CoordinatorTarget(manager project.Session, key string) (TurnTarget, error) {
	if !completeRefs(key) {
		return TurnTarget{}, ErrChanged
	}
	if manager != s.project.Manager {
		return TurnTarget{}, ErrAuthority
	}
	e, err := entry(s.db, manager)
	if err != nil {
		return TurnTarget{}, err
	}
	if e == nil {
		return TurnTarget{}, ErrAuthority
	}
	return turnTarget(s.db, e.CoordinatorJob, key)
}

func (s *Store) TakeCoordination(manager project.Session, t TurnTarget, revision, evidence string) (Reservation, error) {
	if manager != s.project.Manager {
		return Reservation{}, ErrAuthority
	}
	if _, err := s.project.Revision(revision); err != nil {
		return Reservation{}, err
	}
	err := s.change(func(tx *sql.Tx) error {
		e, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if e == nil || e.CoordinatorJob != t.Job {
			return ErrAuthority
		}
		return t.reserve(tx, evidence)
	})
	if err != nil {
		return Reservation{}, err
	}
	return t.reservation(evidence), nil
}
