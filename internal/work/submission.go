package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"gui2/internal/project"
)

// Target is the runner's record of the prepared environment, not a path
// chosen by an implementer at submit time.
type Target struct {
	Attempt
	Root, Base string
	Session    project.Session
}

func (s *Store) Attach(t Target) error {
	if !filepath.IsAbs(t.Root) || !filepath.IsAbs(t.Session.Home) || t.Session.ID == "" || t.Base == "" {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		var initial bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE home=? AND session=?)`, t.Session.Home, t.Session.ID).Scan(&initial); err != nil {
			return err
		}
		if initial || t.Session == s.project.Manager {
			return ErrAttempt
		}
		_, err := tx.Exec(`INSERT INTO targets(ticket,attempt,root,base,home,session)
		 SELECT ticket,attempt,?,?,?,? FROM attempts WHERE ticket=? AND attempt=? AND submission IS NULL
		 ON CONFLICT(ticket,attempt) DO NOTHING`, t.Root, t.Base, t.Session.Home, t.Session.ID, t.Ticket, t.Number)
		if err != nil {
			return err
		}
		actual, err := target(tx, t.Attempt)
		if err != nil {
			return err
		}
		if actual != t {
			return ErrChanged
		}
		return nil
	})
}

type queryer interface{ QueryRow(string, ...any) *sql.Row }

func target(q queryer, a Attempt) (Target, error) {
	t := Target{Attempt: a}
	err := q.QueryRow(`SELECT root,base,home,session FROM targets WHERE ticket=? AND attempt=?`, a.Ticket, a.Number).Scan(&t.Root, &t.Base, &t.Session.Home, &t.Session.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrAttempt
	}
	return t, err
}

func (s *Store) Target(a Attempt, session project.Session) (Target, error) {
	t, err := target(s.db, a)
	if err != nil {
		return Target{}, err
	}
	if session != t.Session {
		return Target{}, ErrAttempt
	}
	return t, nil
}

// Assigned is the ticket this session works on, at its latest attempt.
func (s *Store) Assigned(session project.Session) (Target, error) {
	var a Attempt
	err := s.db.QueryRow(`SELECT ticket,attempt FROM targets WHERE home=? AND session=? ORDER BY attempt DESC LIMIT 1`, session.Home, session.ID).Scan(&a.Ticket, &a.Number)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrAttempt
	}
	if err != nil {
		return Target{}, err
	}
	return target(s.db, a)
}

type Report struct{ Changes, Verification, Tests, Refactoring, Limits, OpenIssues string }
type Submission struct {
	Attempt
	Revision, Run string
	Report        Report
}
type Receipt struct {
	Submission
	Files, Submitted string
}

// Receipt is deliberately independent of the current worktree. A retry
// must consult it even if the implementer has moved on or the tree is gone.
func (s *Store) Receipt(a Attempt) (*Receipt, error) { return receipt(s.db, a) }
func receipt(q queryer, a Attempt) (*Receipt, error) {
	var payload, stamp sql.NullString
	err := q.QueryRow(`SELECT submission,submitted FROM attempts WHERE ticket=? AND attempt=?`, a.Ticket, a.Number).Scan(&payload, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAttempt
	}
	if err != nil || !payload.Valid {
		return nil, err
	}
	var r Receipt
	if err = json.Unmarshal([]byte(payload.String), &r); err != nil {
		return nil, err
	}
	r.Submitted = stamp.String
	return &r, nil
}

// Record atomically turns the charged attempt into pending integration.
// A concurrent retry is reconciled inside the same write transaction.
func (s *Store) Record(sub Submission, files string) (*Receipt, error) {
	var result *Receipt
	err := s.change(func(tx *sql.Tx) error {
		prior, err := receipt(tx, sub.Attempt)
		if err != nil {
			return err
		}
		if prior != nil {
			if prior.Submission != sub {
				return ErrChanged
			}
			result = prior
			return nil
		}
		if _, err = target(tx, sub.Attempt); err != nil {
			return err
		}
		if gone, e := isWithdrawn(tx, sub.Ticket); e != nil {
			return e
		} else if gone {
			return fmt.Errorf("%w: ticket %s was withdrawn", ErrAttempt, sub.Ticket)
		}
		if pending, e := waiting(tx, sub.Attempt); e != nil {
			return e
		} else if pending != 0 {
			return ErrWaiting
		}
		r := Receipt{Submission: sub, Files: files}
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		r.Submitted = now()
		_, err = tx.Exec(`UPDATE attempts SET submission=?,submitted=? WHERE ticket=? AND attempt=?`, string(data), r.Submitted, sub.Ticket, sub.Number)
		result = &r
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
