package work

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gui2/internal/project"
)

// A stream identifies one queue request even if the enqueue response never
// arrives. Only the transaction that creates it may make the external call.
type Landing struct {
	Receipt
	Stream      string
	Observation *Observation
	Cause       string
}

type Observation struct {
	Base, QueueID, Combined, Evidence string
	Failure                           string // empty only for a verified publication
}

func landing(q queryer, a Attempt) (Landing, error) {
	r, err := receipt(q, a)
	if err != nil {
		return Landing{}, err
	}
	if r == nil {
		return Landing{}, ErrAttempt
	}
	l := Landing{Receipt: *r}
	var data, cause sql.NullString
	err = q.QueryRow(`SELECT stream,observation,cause FROM landings WHERE ticket=? AND attempt=?`, a.Ticket, a.Number).Scan(&l.Stream, &data, &cause)
	if err != nil {
		return Landing{}, err
	}
	if data.Valid {
		if err = json.Unmarshal([]byte(data.String), &l.Observation); err != nil {
			return Landing{}, err
		}
	}
	l.Cause = cause.String
	return l, nil
}

var ErrNotQueued = errors.New("submission not offered for landing")

func (s *Store) Landing(a Attempt) (Landing, error) {
	l, err := landing(s.db, a)
	if errors.Is(err, sql.ErrNoRows) {
		return Landing{}, ErrNotQueued
	}
	return l, err
}

func (s *Store) BeginLanding(a Attempt) (Landing, bool, error) {
	var l Landing
	var first bool
	err := s.change(func(tx *sql.Tx) error {
		var err error
		l, err = landing(tx, a)
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = activeTicket(tx, a.Ticket); err != nil {
			return err
		}
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO landings(ticket,attempt,stream,started) VALUES(?,?,?,?)`, a.Ticket, a.Number, fmt.Sprintf("gui2-%x", id), now())
		if err != nil {
			return err
		}
		first = true
		l, err = landing(tx, a)
		return err
	})
	if err != nil {
		return Landing{}, false, err
	}
	return l, first, nil
}

// Observe accepts in-flight outcomes during pause but never changes an
// earlier observation. In particular a late pass cannot erase a refusal.
func (s *Store) Observe(a Attempt, o Observation) error {
	if o.Evidence == "" || (o.Base == "" && o.Failure != "merge-conflict") || (o.Failure == "" && (o.Combined == "" || o.QueueID == "")) {
		return errors.New("missing landing evidence")
	}
	return s.change(func(tx *sql.Tx) error {
		l, err := landing(tx, a)
		if err != nil {
			return err
		}
		if l.Observation != nil {
			if *l.Observation != o {
				return ErrChanged
			}
			return nil
		}
		data, err := json.Marshal(o)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE landings SET observation=?,observed=? WHERE ticket=? AND attempt=?`, string(data), now(), a.Ticket, a.Number)
		return err
	})
}

// Complete records the separate judgment that the landed behavior meets
// the ticket criteria. It never accepts a stage.
func (s *Store) Complete(manager project.Session, a Attempt, evidence string) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	if evidence == "" {
		return errors.New("ticket acceptance evidence required")
	}
	return s.change(func(tx *sql.Tx) error {
		l, err := landing(tx, a)
		if err != nil {
			return err
		}
		if l.Observation == nil || l.Observation.Failure != "" {
			return ErrAttempt
		}
		res, err := tx.Exec(`UPDATE tickets SET completed=? WHERE ticket=? AND (completed IS NULL OR completed=?)`, evidence, a.Ticket, evidence)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrChanged
		}
		return err
	})
}

// CorrectionInput supplies the immutable order and original target for
// session preflight. It neither records cause nor charges a new attempt.
func (s *Store) CorrectionInput(manager project.Session, failed Attempt) (Assignment, Target, error) {
	if manager != s.project.Manager {
		return Assignment{}, Target{}, ErrAuthority
	}
	return correctionInput(s.db, failed)
}

func correctionInput(q queryer, failed Attempt) (Assignment, Target, error) {
	t, err := target(q, failed)
	if err != nil {
		return Assignment{}, Target{}, err
	}
	var details string
	if err = q.QueryRow(`SELECT details FROM tickets WHERE ticket=? AND completed IS NULL`, failed.Ticket).Scan(&details); err != nil {
		return Assignment{}, Target{}, err
	}
	a := Assignment{Attempt: Attempt{failed.Ticket, failed.Number + 1}}
	err = json.Unmarshal([]byte(details), &a.Order)
	return a, t, err
}

// RecordCause preserves a completed investigation independently of deciding
// whether code needs to change. Like other in-flight evidence it may arrive
// during pause. It never gives permission to launch, submit or publish.
func (s *Store) RecordCause(actor project.Session, failed Attempt, cause string) error {
	return s.change(func(tx *sql.Tx) error {
		if actor != s.project.Manager {
			if err := coordinator(tx, actor); err != nil {
				return err
			}
			var normal bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM normal_claims WHERE ticket=?)`, failed.Ticket).Scan(&normal); err != nil {
				return err
			}
			if !normal {
				return ErrAuthority
			}
		}
		return recordCause(tx, actor, failed, cause)
	})
}

func recordCause(tx *sql.Tx, actor project.Session, failed Attempt, cause string) error {
	if strings.TrimSpace(cause) == "" {
		return errors.New("investigated cause required")
	}
	l, err := landing(tx, failed)
	if err != nil {
		return err
	}
	if l.Observation == nil || l.Observation.Failure == "" {
		return ErrAttempt
	}
	if l.Cause != "" {
		if l.Cause != cause {
			return ErrChanged
		}
		// Replaying an earlier investigation never changes its author or time,
		// nor supplies missing attribution for a legacy cause.
		return nil
	}
	if _, err = tx.Exec(`UPDATE landings SET cause=? WHERE ticket=? AND attempt=?`, cause, failed.Ticket, failed.Number); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO investigations(ticket,attempt,home,session,recorded) VALUES(?,?,?,?,?)`, failed.Ticket, failed.Number, actor.Home, actor.ID, now())
	return err
}

// Correct is called under the original ticket lock after an assisted
// investigation. Require the actual manager for this handover, not a role
// label. Charge another attempt even at capacity, leaving the allowance alone.
func (s *Store) Correct(manager project.Session, failed Attempt, cause string) (Assignment, Target, error) {
	if manager != s.project.Manager || cause == "" {
		return Assignment{}, Target{}, ErrAuthority
	}
	var a Assignment
	var t Target
	err := s.change(func(tx *sql.Tx) error {
		if _, err := activeTicket(tx, failed.Ticket); err != nil {
			return err
		}
		if err := recordCause(tx, manager, failed, cause); err != nil {
			return err
		}
		// A prior investigation does not imply a launch. A successor does.
		var successor bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attempts WHERE ticket=? AND attempt>?)`, failed.Ticket, failed.Number).Scan(&successor)
		if err != nil {
			return err
		}
		if successor {
			return ErrOwned
		}
		a, t, err = correctionInput(tx, failed)
		if err != nil {
			return err
		}
		a.Started = now()
		a.launch = &launchClaim{a.Attempt, a.Started}
		t.Attempt = a.Attempt
		if _, err = tx.Exec(`INSERT INTO attempts(ticket,attempt,started) VALUES(?,?,?)`, a.Ticket, a.Number, a.Started); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO targets(ticket,attempt,root,base,home,session) VALUES(?,?,?,?,?,?)`, t.Ticket, t.Number, t.Root, t.Base, t.Session.Home, t.Session.ID)
		return err
	})
	if err != nil {
		return Assignment{}, Target{}, err
	}
	return a, t, nil
}
