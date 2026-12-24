package work

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"gui2/internal/project"
)

var ErrReserved = errors.New("role turn already reserved; inspect the original execution")

// The entry remains the source of pending jobs. Each execution has its own
// evidence directory. Only one that was not started, or was lost, permits a new one.
type Launch struct {
	Job, Evidence, Reserved string
	NotStarted              string           `json:",omitempty"`
	Session                 *project.Session `json:",omitempty"`
	Attached                string           `json:",omitempty"`
}

const launchSchema = `
CREATE TABLE IF NOT EXISTS initial_launches (
 job TEXT NOT NULL, evidence TEXT PRIMARY KEY NOT NULL, reserved TEXT NOT NULL,
 not_started TEXT, home TEXT, session TEXT, attached TEXT,
 CHECK((home IS NULL AND session IS NULL AND attached IS NULL) OR
       (home IS NOT NULL AND session IS NOT NULL AND attached IS NOT NULL AND not_started IS NULL)),
 UNIQUE(home,session)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_initial_launch ON initial_launches(job) WHERE not_started IS NULL;`

// Reservation is one start of a job. The caller that won it has it, and
// Unconfirmed lists those that may have been lost.
type Reservation struct{ Job, evidence string }

// ReserveInitial does not ask for the assignment in force: the agent starts with
// the one its input was made from.
func (s *Store) ReserveInitial(job, evidence string) (Reservation, error) {
	return s.reserveLaunch(job, evidence, func(tx *sql.Tx) error {
		e, err := entry(tx, s.project.Manager)
		if err != nil {
			return err
		}
		if e == nil {
			return ErrAuthority
		}
		if job != e.CoordinatorJob && job != e.ArchitectureJob && job != TestEngineer {
			return ErrAttempt
		}
		return nil
	})
}

// The first process for each role or delegation uses the same durable
// reservation. Check the source of the assignment in the same transaction.
func (s *Store) reserveLaunch(job, evidence string, eligible func(*sql.Tx) error) (Reservation, error) {
	if !filepath.IsAbs(evidence) {
		return Reservation{}, ErrAttempt
	}
	err := s.change(func(tx *sql.Tx) error {
		if err := eligible(tx); err != nil {
			return err
		}
		var paused bool
		if err := tx.QueryRow(`SELECT paused FROM project_control`).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		res, err := tx.Exec(`INSERT INTO initial_launches(job,evidence,reserved) VALUES(?,?,?) ON CONFLICT DO NOTHING`, job, evidence, now())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrReserved
		}
		return err
	})
	if err != nil {
		return Reservation{}, err
	}
	return Reservation{job, evidence}, nil
}

// Unconfirmed lists the first starts without a conversation. One whose lock is
// free was lost, because its agent has that lock too. The two of a comparison are left out: their caller sees it.
func (s *Store) Unconfirmed() ([]Reservation, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return list(tx, func(rows *sql.Rows, r *Reservation) error { return rows.Scan(&r.Job, &r.evidence) },
		`SELECT job,evidence FROM initial_launches WHERE session IS NULL AND not_started IS NULL
 AND job NOT IN (SELECT first_call FROM interface_comparisons UNION SELECT second_call FROM interface_comparisons)`)
}

// NotStarted makes the job due again. It is for a process that could not be
// created, or that ended, and its agent too, before anybody knew the conversation.
func (s *Store) NotStarted(r Reservation, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE initial_launches SET not_started=? WHERE job=? AND evidence=? AND session IS NULL AND not_started IS NULL`, reason, r.Job, r.evidence)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrAttempt
		}
		// A planner that never started has only this assignment.
		if _, err = tx.Exec(`DELETE FROM planner_assignments WHERE planner=?`, r.Job); err != nil {
			return err
		}
		// The launch and its evidence stay. A design has another row for its start.
		_, err = tx.Exec(`DELETE FROM design_starts WHERE ?='`+designJob("")+`'||review`, r.Job)
		return err
	})
}

// AttachInitial records the session observed by Sessions, even if a pause
// has since taken effect. This is not permission to wake it or a sign-out.
func (s *Store) AttachInitial(r Reservation, ref project.Session) error {
	if !filepath.IsAbs(ref.Home) || strings.TrimSpace(ref.ID) == "" || ref == s.project.Manager {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		var taken bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM targets WHERE home=? AND session=?) OR EXISTS(SELECT 1 FROM initial_launches WHERE home=? AND session=? AND evidence<>?)`, ref.Home, ref.ID, ref.Home, ref.ID, r.evidence).Scan(&taken)
		if err != nil {
			return err
		}
		if taken {
			return ErrAttempt
		}
		res, err := tx.Exec(`UPDATE initial_launches SET home=?,session=?,attached=coalesce(attached,?) WHERE job=? AND evidence=? AND not_started IS NULL AND (session IS NULL OR (home=? AND session=?))`, ref.Home, ref.ID, now(), r.Job, r.evidence, ref.Home, ref.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrAttempt
		}
		return err
	})
}

const launchQuery = `SELECT job,evidence,reserved,coalesce(not_started,''),home,session,coalesce(attached,'') FROM initial_launches`

func scanLaunch(row interface{ Scan(...any) error }, l *Launch) error {
	var home, id sql.NullString
	if err := row.Scan(&l.Job, &l.Evidence, &l.Reserved, &l.NotStarted, &home, &id, &l.Attached); err != nil {
		return err
	}
	if id.Valid {
		l.Session = &project.Session{Home: home.String, ID: id.String}
	}
	return nil
}

func launches(tx *sql.Tx) ([]Launch, error) {
	rows, err := tx.Query(launchQuery + ` ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Launch
	for rows.Next() {
		var l Launch
		if err = scanLaunch(rows, &l); err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	return result, rows.Err()
}
