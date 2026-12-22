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

type Attempt struct {
	Ticket string
	Number int
}
type Assignment struct {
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
	var a Assignment
	normal, err := s.normalOrder(ticket, revision)
	if err != nil {
		return a, err
	}
	err = s.change(func(tx *sql.Tx) error {
		var slots int
		var err error
		if normal != nil {
			slots, err = productionRoom(tx)
			if err != nil {
				return err
			}
			if err = normal.bind(tx); err != nil {
				return err
			}
			a.Order = normal.Order
		} else {
			slots, err = active(tx)
			if err != nil {
				return err
			}
			var details string
			var taken bool
			err = tx.QueryRow(`SELECT details, EXISTS(SELECT 1 FROM attempts WHERE ticket=?) FROM tickets WHERE ticket=?`, ticket, ticket).Scan(&details, &taken)
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("no prepared order")
			}
			if err != nil {
				return err
			}
			if taken {
				return ErrOwned
			}
			if err = json.Unmarshal([]byte(details), &a.Order); err != nil {
				return err
			}
			if revision != a.Order.Revision {
				return ErrStale
			}
			if err = current(tx, a.Order.Stage, revision); err != nil {
				return err
			}
		}
		for _, dep := range a.Order.Requires {
			var ready bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=? AND completed IS NOT NULL)`, dep).Scan(&ready); err != nil {
				return err
			}
			if !ready {
				return fmt.Errorf("%w: %s", ErrDependency, dep)
			}
		}
		for _, ref := range a.Order.RequiresStages {
			if normal != nil {
				var covered bool
				if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM normal_coverage WHERE stage=? AND revision=?)`, ref.Stage, ref.Revision).Scan(&covered); err != nil {
					return err
				}
				if !covered {
					return fmt.Errorf("%w: stage %s at %s has no delivery", ErrDependency, ref.Stage, ref.Revision)
				}
				ref.Stage = stageKey(ref)
			} else if err = current(tx, ref.Stage, ref.Revision); err != nil {
				return err
			}
			accepted, e := acceptance(tx, ref)
			if e != nil {
				return e
			}
			if accepted == nil {
				return fmt.Errorf("%w: stage %s at %s not accepted", ErrDependency, ref.Stage, ref.Revision)
			}
		}
		var charged int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM attempts WHERE submission IS NULL`).Scan(&charged); err != nil {
			return err
		}
		if charged >= slots {
			return ErrCapacity
		}
		a.Attempt = Attempt{ticket, 1}
		a.Started = now()
		_, err = tx.Exec(`INSERT INTO attempts(ticket,attempt,started) VALUES(?,?,?)`, ticket, a.Number, a.Started)
		return err
	})
	if err != nil {
		return Assignment{}, err
	}
	return a, nil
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
		if q != nil {
			return ErrWaiting
		}
		return nil
	})
}
