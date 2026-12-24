package work

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gui2/internal/project"
)

// AssignmentChange replaces the project's assignment while production goes on.
// Decision has the words it rests on, and where they are recorded.
type AssignmentChange struct{ AssignmentRevision, Previous, Decision, Recorded string }

// The changes are a chain that starts at the production entry. A revision can
// occur in it more than once, because going back is a change like any other.
// Follows is the latest planning decision of the manager before the change.
// It says which releases came first, which the recorded times cannot: the
// clock can be set, and its offset changes.
const directionSchema = `
CREATE TABLE IF NOT EXISTS assignment_changes (
 number INTEGER PRIMARY KEY, assignment TEXT NOT NULL, previous TEXT NOT NULL CHECK(previous<>assignment),
 decision TEXT NOT NULL, follows TEXT REFERENCES planning_reviews(ref), recorded TEXT NOT NULL,
 UNIQUE(previous,assignment,decision)
);`

// assignmentChanges returns the changes after that many planning decisions, in
// order. With 0 it returns them all.
func assignmentChanges(tx *sql.Tx, decisions int64) ([]AssignmentChange, error) {
	rows, err := tx.Query(`SELECT assignment,previous,decision,recorded FROM assignment_changes
 WHERE coalesce((SELECT rowid FROM planning_reviews WHERE ref=follows),0)>=? ORDER BY number`, decisions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []AssignmentChange
	for rows.Next() {
		var c AssignmentChange
		if err = rows.Scan(&c.AssignmentRevision, &c.Previous, &c.Decision, &c.Recorded); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// inForce says which assignment counts now, given all changes.
func (e Entry) inForce(changes []AssignmentChange) string {
	if len(changes) == 0 {
		return e.AssignmentRevision
	}
	return changes[len(changes)-1].AssignmentRevision
}

func assignmentInForce(tx *sql.Tx, e Entry) (string, error) {
	changes, err := assignmentChanges(tx, 0)
	return e.inForce(changes), err
}

// ChangeAssignment records that another retained assignment is in force. It
// starts, stops and releases nothing and tells nobody. A repeat returns the
// first receipt, also when that assignment was replaced since.
func (s *Store) ChangeAssignment(manager project.Session, c AssignmentChange) (AssignmentChange, error) {
	if manager != s.project.Manager {
		return AssignmentChange{}, ErrAuthority
	}
	c.Decision = strings.TrimSpace(c.Decision)
	if c.Decision == "" {
		return AssignmentChange{}, errors.New("the decision that the changed assignment rests on required")
	}
	_, missing := s.project.Revision(c.AssignmentRevision)
	err := s.change(func(tx *sql.Tx) error {
		e, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if e == nil {
			return fmt.Errorf("%w: production has not begun, gui2 production begin comes first", ErrAuthority)
		}
		err = tx.QueryRow(`SELECT recorded FROM assignment_changes WHERE previous=? AND assignment=? AND decision=?`, c.Previous, c.AssignmentRevision, c.Decision).Scan(&c.Recorded)
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		current, err := assignmentInForce(tx, *e)
		if err != nil {
			return err
		}
		if c.Previous != current {
			return fmt.Errorf("Previous is not the assignment in force, which is %s", current)
		}
		if c.AssignmentRevision == current {
			return fmt.Errorf("nothing would change: %s is the assignment in force", current)
		}
		if missing != nil {
			return fmt.Errorf("changed assignment: %w", missing)
		}
		c.Recorded = now()
		_, err = tx.Exec(`INSERT INTO assignment_changes(assignment,previous,decision,follows,recorded)
 VALUES(?,?,?,(SELECT ref FROM planning_reviews ORDER BY rowid DESC LIMIT 1),?)`, c.AssignmentRevision, c.Previous, c.Decision, c.Recorded)
		return err
	})
	if err != nil {
		return AssignmentChange{}, err
	}
	return c, nil
}

// direction is what a review of a design is judged against: the assignment in
// force, and the changes since the manager last released that design for
// planning. Then the manager compared it with the assignment of that time.
type direction struct {
	inForce string
	since   []AssignmentChange
}

func (s *Store) direction(tx *sql.Tx, output string) (direction, error) {
	var d direction
	e, err := entry(tx, s.project.Manager)
	if err != nil {
		return d, err
	}
	if e == nil {
		return d, ErrAuthority
	}
	if d.inForce, err = assignmentInForce(tx, *e); err != nil {
		return d, err
	}
	var direct bool
	if err = tx.QueryRow(`SELECT ? IN `+undesigned, output).Scan(&direct); err != nil || direct {
		return d, err
	}
	var released int64
	if err = tx.QueryRow(`SELECT rowid FROM planning_reviews WHERE output=? AND decision='release' ORDER BY rowid DESC LIMIT 1`, output).Scan(&released); err != nil {
		return d, fmt.Errorf("release of design %s: %w", output, err)
	}
	d.since, err = assignmentChanges(tx, released)
	return d, err
}
