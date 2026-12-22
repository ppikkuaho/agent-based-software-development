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
// evidence directory. Only a definite failure to start permits a new one.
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
CREATE UNIQUE INDEX IF NOT EXISTS one_initial_launch ON initial_launches(job) WHERE not_started IS NULL;` + turnSchema

// Reservation is returned only to the caller that won the start. In
// particular, reading the inventory does not grant the right to retry.
type Reservation struct {
	job, evidence string
	design        *DesignStart
	returned      *DesignReturn
	resume        project.Session
}

// The planner's existing receipts also carry its release and detail links.
func (r Reservation) recallTable() string {
	if r.job == Planner {
		return "planner_recalls"
	}
	return "role_turns"
}

func (s *Store) ReserveInitial(candidate Entry, job, evidence string) (Reservation, error) {
	return s.reserveLaunch(job, evidence, func(tx *sql.Tx) error {
		e, err := entry(tx, s.project.Manager)
		if err != nil {
			return err
		}
		if e == nil {
			return ErrAuthority
		}
		if *e != candidate || (job != e.CoordinatorJob && job != e.ArchitectureJob) {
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
	return Reservation{job: job, evidence: evidence}, nil
}

// NotStarted is only for a synchronous process creation failure. No exit
// status, missing session event or loss of the owner qualifies.
func (s *Store) NotStarted(r Reservation, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		if r.resume.ID != "" {
			res, err = tx.Exec(`UPDATE `+r.recallTable()+` SET not_started=? WHERE evidence=? AND confirmed IS NULL AND not_started IS NULL`, reason, r.evidence)
		} else {
			res, err = tx.Exec(`UPDATE initial_launches SET not_started=? WHERE job=? AND evidence=? AND session IS NULL AND not_started IS NULL`, reason, r.job, r.evidence)
		}
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrAttempt
		}
		if r.returned != nil {
			return undoDesignReturn(tx, *r.returned)
		}
		if r.job == Planner {
			_, err = tx.Exec(`DELETE FROM planner_assignments WHERE evidence=?`, r.evidence)
			return err
		}
		// Preserve the failed launch and its evidence. Only remove the charge
		// that this reservation created; no designer process ever started.
		if d := r.design; d != nil {
			res, err = tx.Exec(`DELETE FROM design_starts WHERE revision=? AND assignment=? AND review=? AND started=? AND finished IS NULL`, d.Revision, d.ID, d.Review, d.Started)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return ErrAttempt
			}
		}
		return nil
	})
}

// AttachInitial records the session observed by Sessions, even if a pause
// has since taken effect. This is not permission to wake it or a sign-out.
func (s *Store) AttachInitial(r Reservation, ref project.Session) error {
	if !filepath.IsAbs(ref.Home) || strings.TrimSpace(ref.ID) == "" || ref == s.project.Manager {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		if r.resume.ID != "" {
			return confirmRecall(tx, r, ref)
		}
		var taken bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM targets WHERE home=? AND session=?) OR EXISTS(SELECT 1 FROM initial_launches WHERE home=? AND session=? AND evidence<>?)`, ref.Home, ref.ID, ref.Home, ref.ID, r.evidence).Scan(&taken)
		if err != nil {
			return err
		}
		if taken {
			return ErrAttempt
		}
		res, err := tx.Exec(`UPDATE initial_launches SET home=?,session=?,attached=coalesce(attached,?) WHERE job=? AND evidence=? AND not_started IS NULL AND (session IS NULL OR (home=? AND session=?))`, ref.Home, ref.ID, now(), r.job, r.evidence, ref.Home, ref.ID)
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

func confirmRecall(tx *sql.Tx, r Reservation, ref project.Session) error {
	if r.resume != ref {
		return ErrAttempt
	}
	res, err := tx.Exec(`UPDATE `+r.recallTable()+` SET confirmed=coalesce(confirmed,?) WHERE evidence=? AND not_started IS NULL`, now(), r.evidence)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrAttempt
	}
	return err
}
