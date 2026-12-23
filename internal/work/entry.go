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
// identities, even after a pause. A later assignment is a Change, not a
// second production start. No agent or external operation runs in this tx.
func (s *Store) Begin(manager project.Session, p Production) (Entry, error) {
	if manager != s.project.Manager {
		return Entry{}, ErrAuthority
	}
	if strings.TrimSpace(p.AssignmentRevision) == "" || strings.TrimSpace(p.VerificationRef) == "" || strings.TrimSpace(p.AuthorizationRef) == "" {
		return Entry{}, errors.New("reviewed assignment revision, verification reference and the user's go-ahead (AuthorizationRef) required")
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
				return fmt.Errorf("%w: production has begun; gui2 production change records a changed assignment", ErrChanged)
			}
			result = *old
			return nil
		}
		var paused bool
		if err = tx.QueryRow(`SELECT paused FROM project_control`).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return ErrPaused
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
