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

// NotOffered gives back a reservation whose external call certainly had no
// effect. Only the caller that made that call can know this.
func (s *Store) NotOffered(l Landing) error {
	res, err := s.db.Exec(`DELETE FROM landings WHERE ticket=? AND attempt=? AND stream=? AND observation IS NULL`, l.Ticket, l.Number, l.Stream)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrAttempt
	}
	return err
}

// Observe accepts in-flight outcomes during pause but never changes an
// earlier observation. In particular a late pass cannot erase a refusal.
// Publication completes an ordinary ticket (owner, 2026-12-23). The
// coordinator judges the stage, not each ticket.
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
		if _, err = tx.Exec(`UPDATE landings SET observation=?,observed=? WHERE ticket=? AND attempt=?`, string(data), now(), a.Ticket, a.Number); err != nil {
			return err
		}
		normal, err := normalTicket(tx, a.Ticket)
		if err != nil || !normal || o.Failure != "" {
			return err
		}
		if err = complete(tx, a, "on main at "+o.Combined, project.Session{}); err != nil {
			return err
		}
		return reviewDirect(tx, a.Ticket, o.Combined)
	})
}

// The bound manager can relay during assisted delivery. The actual
// coordinator can act independently only on this project's normal work.
func (s *Store) deliveryActor(q queryer, actor project.Session, ticket string) error {
	if actor == s.project.Manager {
		return nil
	}
	if err := coordinator(q, actor); err != nil {
		return err
	}
	normal, err := normalTicket(q, ticket)
	if err != nil {
		return err
	}
	if !normal {
		return ErrAuthority
	}
	return nil
}

func normalTicket(q queryer, ticket string) (bool, error) {
	var normal bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM normal_claims WHERE ticket=?1 UNION ALL SELECT 1 FROM finding_fixes WHERE ticket=?1)`, ticket).Scan(&normal)
	return normal, err
}

// Complete is the manager's judgment that a landed trial ticket meets its
// criteria. It never accepts a stage.
func (s *Store) Complete(manager project.Session, a Attempt, evidence string) error {
	return s.change(func(tx *sql.Tx) error {
		normal, err := normalTicket(tx, a.Ticket)
		if err != nil {
			return err
		}
		if manager != s.project.Manager || normal {
			return ErrAuthority
		}
		if strings.TrimSpace(evidence) == "" {
			return errors.New("ticket acceptance evidence required")
		}
		l, err := landing(tx, a)
		if err != nil {
			return err
		}
		if l.Observation == nil || l.Observation.Failure != "" {
			return ErrAttempt
		}
		return complete(tx, a, evidence, manager)
	})
}

func complete(tx *sql.Tx, a Attempt, evidence string, by project.Session) error {
	var old sql.NullString
	if err := tx.QueryRow(`SELECT completed FROM tickets WHERE ticket=?`, a.Ticket).Scan(&old); err != nil {
		return err
	}
	if old.Valid {
		if old.String != evidence {
			return ErrChanged
		}
		return nil // No changing attribution or inventing it on a legacy receipt.
	}
	if _, err := tx.Exec(`UPDATE tickets SET completed=? WHERE ticket=?`, evidence, a.Ticket); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO completions(ticket,attempt,home,session,recorded) VALUES(?,?,?,?,?)`, a.Ticket, a.Number, by.Home, by.ID, now())
	return err
}

// RecordCause preserves a completed investigation independently of deciding
// whether code needs to change. Like other in-flight evidence it may arrive
// during pause. It never gives permission to launch, submit or publish.
func (s *Store) RecordCause(actor project.Session, failed Attempt, cause string) error {
	return s.change(func(tx *sql.Tx) error {
		if err := s.deliveryActor(tx, actor, failed.Ticket); err != nil {
			return err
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

// Correct returns a refused submission to its original implementer as the next
// attempt. It is charged even at capacity, leaving the allowance alone. The
// worker is not running yet: Execution tells it through the message link.
func (s *Store) Correct(actor project.Session, failed Attempt, cause string) (Target, error) {
	var t Target
	err := s.change(func(tx *sql.Tx) error {
		if err := s.deliveryActor(tx, actor, failed.Ticket); err != nil {
			return err
		}
		if err := stillIts(tx, failed); err != nil {
			return err
		}
		if _, err := activeTicket(tx, failed.Ticket); err != nil {
			return err
		}
		if err := recordCause(tx, actor, failed, cause); err != nil {
			return err
		}
		var successor bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attempts WHERE ticket=? AND attempt>?)`, failed.Ticket, failed.Number).Scan(&successor)
		if err != nil {
			return err
		}
		if successor {
			return ErrOwned
		}
		if t, err = target(tx, failed); err != nil {
			return err
		}
		t.Number++
		if _, err = tx.Exec(`INSERT INTO attempts(ticket,attempt,started) VALUES(?,?,?)`, t.Ticket, t.Number, now()); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO targets(ticket,attempt,root,base,home,session) VALUES(?,?,?,?,?,?)`, t.Ticket, t.Number, t.Root, t.Base, t.Session.Home, t.Session.ID)
		return err
	})
	if err != nil {
		return Target{}, err
	}
	return t, nil
}
