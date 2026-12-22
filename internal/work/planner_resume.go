package work

import (
	"database/sql"
	"errors"
	"path/filepath"

	"gui2/internal/project"
)

// A planner has one physical session. Subsequent processes confirm it;
// neither a second attachment nor a new identity is a valid fallback.
type PlannerTarget struct {
	Session  project.Session
	Evidence string // previous turn, checked by the runner before recall
}

const plannerRecallSchema = `
CREATE TABLE IF NOT EXISTS planner_recalls (
 evidence TEXT PRIMARY KEY NOT NULL, job TEXT NOT NULL, reserved TEXT NOT NULL,
 confirmed TEXT, not_started TEXT, CHECK(confirmed IS NULL OR not_started IS NULL)
);`

func plannerTarget(q queryer) (PlannerTarget, error) {
	var target PlannerTarget
	// An unknown first launch, unconfirmed wake, or missing plan must be
	// investigated. A quiet process alone is not professional completion.
	err := q.QueryRow(`SELECT l.home,l.session,a.evidence FROM initial_launches l
 JOIN planner_assignments a ON 1=1
 WHERE l.job=? AND l.session IS NOT NULL AND NOT EXISTS (
 SELECT 1 FROM planner_assignments p LEFT JOIN planner_recalls r USING(evidence)
 WHERE (p.evidence<>l.evidence AND r.confirmed IS NULL)
 OR NOT EXISTS(SELECT 1 FROM plans WHERE job=p.job))
 ORDER BY a.rowid DESC LIMIT 1`, Planner).Scan(&target.Session.Home, &target.Session.ID, &target.Evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return PlannerTarget{}, ErrReserved
	}
	return target, err
}

func (s *Store) PlannerTarget() (PlannerTarget, error) { return plannerTarget(s.db) }

// TakeNextPlanning compares the actual target and previous turn again at
// the final start boundary. Reserve the wake and assignment together.
func (s *Store) TakeNextPlanning(target PlannerTarget, request PlanningRequest, evidence string) (Reservation, error) {
	if !filepath.IsAbs(evidence) {
		return Reservation{}, ErrAttempt
	}
	_, start, err := s.preparePlanning(request)
	if err != nil {
		return Reservation{}, err
	}
	err = s.change(func(tx *sql.Tx) error {
		actual, err := plannerTarget(tx)
		if err != nil {
			return err
		}
		if actual != target {
			return ErrStale
		}
		var paused bool
		if err = tx.QueryRow(`SELECT paused FROM project_control`).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		if err = s.assignPlanning(tx, request, start, evidence); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO planner_recalls(evidence,job,reserved) VALUES(?,?,?)`, evidence, request.Job, now())
		return err
	})
	if err != nil {
		return Reservation{}, err
	}
	return Reservation{job: Planner, evidence: evidence, resume: target.Session}, nil
}

func confirmPlanner(tx *sql.Tx, r Reservation, ref project.Session) error {
	if r.resume != ref {
		return ErrAttempt
	}
	res, err := tx.Exec(`UPDATE planner_recalls SET confirmed=coalesce(confirmed,?) WHERE evidence=? AND not_started IS NULL`, now(), r.evidence)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrAttempt
	}
	return err
}
