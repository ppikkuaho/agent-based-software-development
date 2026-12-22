package work

import (
	"database/sql"
	"errors"
	"path/filepath"

	"gui2/internal/project"
)

// A later explicit assignment uses the original job's lock, session and
// working directory. Previous identifies the last process to inspect.
type TurnTarget struct {
	Job, Launch, Previous, Request string
	Session                        project.Session
}

type Turn struct {
	Job, Request, Evidence, Reserved, Confirmed, NotStarted string
}

const turnSchema = `
CREATE TABLE IF NOT EXISTS role_turns (
 evidence TEXT PRIMARY KEY NOT NULL, launch TEXT NOT NULL REFERENCES initial_launches(evidence),
 request TEXT NOT NULL, reserved TEXT NOT NULL, confirmed TEXT, not_started TEXT,
 CHECK(confirmed IS NULL OR not_started IS NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_role_turn ON role_turns(launch,request) WHERE not_started IS NULL;`

func turns(tx *sql.Tx) ([]Turn, error) {
	rows, err := tx.Query(`SELECT l.job,t.request,t.evidence,t.reserved,coalesce(t.confirmed,''),coalesce(t.not_started,'')
 FROM role_turns t JOIN initial_launches l ON l.evidence=t.launch ORDER BY t.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Turn
	for rows.Next() {
		var t Turn
		if err := rows.Scan(&t.Job, &t.Request, &t.Evidence, &t.Reserved, &t.Confirmed, &t.NotStarted); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

func turnTarget(q queryer, job, request string) (TurnTarget, error) {
	var paused bool
	if err := q.QueryRow(`SELECT paused FROM project_control`).Scan(&paused); err != nil {
		return TurnTarget{}, err
	}
	if paused {
		return TurnTarget{}, ErrPaused
	}
	t := TurnTarget{Job: job, Request: request}
	err := q.QueryRow(`SELECT l.evidence,l.home,l.session,coalesce((SELECT evidence FROM role_turns
 WHERE launch=l.evidence AND not_started IS NULL ORDER BY rowid DESC LIMIT 1),l.evidence)
 FROM initial_launches l WHERE l.job=? AND l.session IS NOT NULL AND NOT EXISTS (
 SELECT 1 FROM role_turns WHERE launch=l.evidence AND not_started IS NULL AND (confirmed IS NULL OR request=?))`, job, request).Scan(&t.Launch, &t.Session.Home, &t.Session.ID, &t.Previous)
	if errors.Is(err, sql.ErrNoRows) {
		return TurnTarget{}, ErrReserved
	}
	return t, err
}

func (s *Store) reserveTurn(t TurnTarget, evidence string, lookup func(queryer, string) (TurnTarget, error)) (Reservation, error) {
	if !filepath.IsAbs(evidence) {
		return Reservation{}, ErrAttempt
	}
	err := s.change(func(tx *sql.Tx) error {
		current, err := lookup(tx, t.Request)
		if err != nil {
			return err
		}
		if current != t {
			return ErrStale
		}
		_, err = tx.Exec(`INSERT INTO role_turns(evidence,launch,request,reserved) VALUES(?,?,?,?)`, evidence, t.Launch, t.Request, now())
		return err
	})
	if err != nil {
		return Reservation{}, err
	}
	return Reservation{job: t.Job, evidence: evidence, resume: t.Session}, nil
}
