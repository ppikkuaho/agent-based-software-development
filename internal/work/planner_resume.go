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
);
CREATE TABLE IF NOT EXISTS detail_turns (
 evidence TEXT PRIMARY KEY NOT NULL REFERENCES planner_recalls(evidence),
 request TEXT NOT NULL, plan TEXT NOT NULL REFERENCES plans(revision), amount TEXT NOT NULL, reason TEXT NOT NULL,
 candidates TEXT NOT NULL, detail TEXT REFERENCES ticket_details(revision), exhausted TEXT,
 CHECK(detail IS NULL OR exhausted IS NULL)
);
CREATE TABLE IF NOT EXISTS planner_rechecks (
 evidence TEXT PRIMARY KEY NOT NULL REFERENCES planner_recalls(evidence),
 release TEXT NOT NULL REFERENCES planning_reviews(ref), previous TEXT NOT NULL REFERENCES plans(revision)
);
-- Preserve the first assignment and each later check. Only a definite
-- non-start can expose the previous turn again.
CREATE VIEW IF NOT EXISTS planner_turns AS
 SELECT a.job,coalesce(c.release,a.release) AS release,coalesce(c.evidence,a.evidence) AS evidence,
 coalesce(c.reserved,a.started) AS started,c.previous FROM planner_assignments a
 LEFT JOIN (SELECT r.job,r.reserved,x.* FROM planner_recalls r JOIN planner_rechecks x USING(evidence)
 WHERE r.not_started IS NULL AND NOT EXISTS (SELECT 1 FROM planner_recalls n
 WHERE n.job=r.job AND n.not_started IS NULL AND n.rowid>r.rowid)) c USING(job);`

func plannerTarget(q queryer) (PlannerTarget, error) {
	var target PlannerTarget
	// An unknown first launch, unconfirmed wake, or missing plan must be
	// investigated. A quiet process alone is not professional completion.
	err := q.QueryRow(`SELECT l.home,l.session,coalesce((SELECT evidence FROM planner_recalls
 WHERE not_started IS NULL ORDER BY rowid DESC LIMIT 1),l.evidence)
 FROM initial_launches l WHERE l.job=? AND l.session IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM planner_recalls WHERE not_started IS NULL AND confirmed IS NULL)
 AND NOT EXISTS (
 SELECT 1 FROM planner_turns p
 LEFT JOIN current_plans c ON c.job=p.job
 WHERE c.revision IS NULL OR c.revision=p.previous)`, Planner).Scan(&target.Session.Home, &target.Session.ID, &target.Evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return PlannerTarget{}, ErrReserved
	}
	return target, err
}

func (s *Store) PlannerTarget() (PlannerTarget, error) { return plannerTarget(s.db) }

// TakeNextPlanning compares the actual target and previous turn again at
// the final start boundary. Reserve the wake and assignment together.
func (s *Store) TakeNextPlanning(target PlannerTarget, request PlanningRequest, evidence string) (Reservation, error) {
	_, start, err := s.preparePlanning(request)
	if err != nil {
		return Reservation{}, err
	}
	return s.reservePlanner(target, request.Job, evidence, func(tx *sql.Tx) error {
		if err := s.assignPlanning(tx, request, start, evidence); !errors.Is(err, ErrReserved) {
			return err
		}
		// One job per output. A later explicit release of that same output
		// permits a fresh comparison, not another job or a silent endorsement.
		res, err := tx.Exec(`INSERT INTO planner_rechecks(evidence,release,previous)
 SELECT ?,?,p.revision FROM current_plans p JOIN planner_assignments a USING(job)
 WHERE p.job=? AND a.release<>? AND NOT EXISTS(
 SELECT 1 FROM planner_rechecks x JOIN planner_recalls r USING(evidence)
 WHERE x.release=? AND r.not_started IS NULL)`, evidence, request.Release, request.Job, request.Release, request.Release)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return ErrReserved
		}
		return err
	})
}

// Initial jobs, rechecks and additional detail share the same session and
// last-turn comparison. Only the work reserved by the recall differs.
func (s *Store) reservePlanner(target PlannerTarget, job, evidence string, assign func(*sql.Tx) error) (Reservation, error) {
	if !filepath.IsAbs(evidence) {
		return Reservation{}, ErrAttempt
	}
	err := s.change(func(tx *sql.Tx) error {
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
		var reused bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE evidence=?) OR EXISTS(SELECT 1 FROM planner_recalls WHERE evidence=?)`, evidence, evidence).Scan(&reused); err != nil {
			return err
		}
		if reused {
			return ErrReserved
		}
		if _, err = tx.Exec(`INSERT INTO planner_recalls(evidence,job,reserved) VALUES(?,?,?)`, evidence, job, now()); err != nil {
			return err
		}
		return assign(tx)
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
