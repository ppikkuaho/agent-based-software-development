package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

var (
	ErrOwned      = errors.New("ticket already assigned or submitted; reconcile the original attempt")
	ErrDependency = errors.New("dependency not complete")
	ErrCapacity   = errors.New("no ordinary implementation slot")
	ErrAttempt    = errors.New("not the active assignment")
)

// unmet is a dependency of a refused claim. It names what the claim waits for,
// so that whoever shows the reason does not have to look for it again.
type unmet struct{ kind, name, text string }

func (u unmet) Error() string { return ErrDependency.Error() + ": " + u.text }
func (u unmet) Unwrap() error { return ErrDependency }

type Attempt struct {
	Ticket string
	Number int
}
type Assignment struct {
	// Only the original start caller receives this capability. Inspection or
	// recovery of a previously attached assignment cannot recreate it.
	launch *launchClaim
	Attempt
	Order   Order
	Started string
}

func active(tx *sql.Tx) (int, error) {
	var slots int
	var paused bool
	err := tx.QueryRow(`SELECT slots,project_control.paused FROM authority JOIN project_control USING(singleton)`).Scan(&slots, &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrAuthority
	}
	if err != nil {
		return 0, err
	}
	if paused {
		return 0, ErrPaused
	}
	return slots, nil
}

// Take is called while Execution holds the ticket lock. An outstanding
// assignment is itself the charge, including during waits and after crashes.
func (s *Store) Take(ticket, revision string) (Assignment, error) {
	normal, err := s.normalOrder(ticket, revision)
	if err != nil {
		return Assignment{}, err
	}
	var a Assignment
	err = s.change(func(tx *sql.Tx) error {
		a, err = take(tx, normal, ticket, revision)
		return err
	})
	if err != nil {
		return Assignment{}, err
	}
	return a, nil
}

func take(tx *sql.Tx, normal *normalOrder, ticket, revision string) (Assignment, error) {
	var a Assignment
	var slots int
	var err error
	if normal != nil {
		slots, err = productionRoom(tx)
		if err != nil {
			return a, err
		}
		if err = normal.bind(tx); err != nil {
			return a, err
		}
		a.Order = normal.Order
	} else {
		slots, err = activeTicket(tx, ticket)
		if err != nil {
			return a, err
		}
		var stage, details string
		var taken bool
		err = tx.QueryRow(`SELECT stage,details, EXISTS(SELECT 1 FROM attempts WHERE ticket=?) FROM tickets WHERE ticket=?`, ticket, ticket).Scan(&stage, &details, &taken)
		if errors.Is(err, sql.ErrNoRows) {
			return a, errors.New("no prepared order")
		}
		if err != nil {
			return a, err
		}
		if taken {
			return a, ErrOwned
		}
		if err = json.Unmarshal([]byte(details), &a.Order); err != nil {
			return a, err
		}
		if revision != a.Order.Revision {
			return a, ErrStale
		}
		if err = current(tx, stage, revision); err != nil {
			return a, err
		}
	}
	for _, dep := range a.Order.Requires {
		var ready bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=? AND completed IS NOT NULL)`, dep).Scan(&ready); err != nil {
			return a, err
		}
		if !ready {
			return a, unmet{NeedsTicket, dep, dep}
		}
	}
	for _, ref := range a.Order.RequiresStages {
		if normal != nil {
			if _, err = acceptedPrerequisite(tx, ref); err != nil {
				return a, err
			}
			continue
		}
		if err = current(tx, ref.Stage, ref.Revision); err != nil {
			return a, err
		}
		accepted, e := acceptance(tx, ref)
		if e != nil {
			return a, e
		}
		if accepted == nil {
			return a, fmt.Errorf("%w: stage %s at %s not accepted", ErrDependency, ref.Stage, ref.Revision)
		}
	}
	charged, err := taken(tx)
	if err != nil {
		return a, err
	}
	if charged >= slots {
		return a, ErrCapacity
	}
	a.Attempt = Attempt{ticket, 1}
	a.Started = now()
	a.launch = &launchClaim{a.Attempt, a.Started}
	_, err = tx.Exec(`INSERT INTO attempts(ticket,attempt,started) VALUES(?,?,?)`, ticket, a.Number, a.Started)
	return a, err
}

// taken counts the implementer places in use.
func taken(tx *sql.Tx) (n int, err error) {
	err = tx.QueryRow(`SELECT COUNT(*) FROM attempts WHERE submission IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn)`).Scan(&n)
	return n, err
}

// MayRun rechecks an existing assignment immediately before launch or wake.
func (s *Store) MayRun(a Attempt) error {
	return s.change(func(tx *sql.Tx) error {
		if _, err := activeTicket(tx, a.Ticket); err != nil {
			return err
		}
		var open bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attempts WHERE ticket=? AND attempt=? AND submission IS NULL)`, a.Ticket, a.Number).Scan(&open)
		if err != nil {
			return err
		}
		if !open {
			return ErrAttempt
		}
		q, e := waiting(tx, a)
		if e != nil {
			return e
		}
		if q != 0 {
			return ErrWaiting
		}
		return nil
	})
}
