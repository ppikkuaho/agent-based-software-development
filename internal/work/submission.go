package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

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

// Root is the folder of an attempt, also after its end.
func (s *Store) Root(a Attempt) (string, error) {
	t, err := target(s.db, a)
	return t.Root, err
}

// Assigned is the ticket this session works on, at its latest attempt, unless
// it was taken from it.
func (s *Store) Assigned(session project.Session) (Target, error) {
	var a Attempt
	err := s.db.QueryRow(`SELECT ticket,attempt FROM targets WHERE home=? AND session=? ORDER BY attempt DESC LIMIT 1`, session.Home, session.ID).Scan(&a.Ticket, &a.Number)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrAttempt
	}
	if err != nil {
		return Target{}, err
	}
	if err = stillIts(s.db, a); err != nil {
		return Target{}, err
	}
	return target(s.db, a)
}

type Report struct{ Changes, Verification, Tests, Refactoring, Limits, OpenIssues Lines }

// Lines is a text that an agent may also give as a list, one text a line.
type Lines string

func (l *Lines) UnmarshalJSON(data []byte) error {
	var list []string
	if json.Unmarshal(data, (*string)(l)) == nil {
		return nil
	}
	if json.Unmarshal(data, &list) != nil {
		return notLines{l}
	}
	*l = Lines(strings.Join(list, "\n"))
	return nil
}

type notLines struct{ at *Lines }

func (notLines) Error() string { return "takes a text or a list of texts" }

// Refusal adds the name of the field, which only the report itself knows, if
// something else was given in one of its Lines.
func Refusal(report any, err error) error {
	var not notLines
	if errors.As(err, &not) {
		for r, i := reflect.ValueOf(report).Elem(), 0; i < r.NumField(); i++ {
			if r.Field(i).Addr().Interface() == any(not.at) {
				return fmt.Errorf("%s %w", r.Type().Field(i).Name, err)
			}
		}
	}
	return err
}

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
