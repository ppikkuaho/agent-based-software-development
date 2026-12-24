package work

import (
	"database/sql"
	"encoding/json"
	"errors"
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
	Earlier []Earlier // implementers it was taken from
	Started string
}

// Earlier is where the work of an implementer is that no longer has the ticket.
type Earlier struct {
	Worktree string `json:",omitempty"` // empty if its start was never confirmed
	Reason   string
}

// Take is called while Execution holds the ticket lock. An outstanding
// assignment is itself the charge, including during waits and after crashes.
func (s *Store) Take(ticket, revision string) (Assignment, error) {
	normal, err := s.unstartedOrder(ticket, revision)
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
		if err = prerequisites(tx, normal.Order); err != nil {
			return a, err
		}
	} else {
		slots, err = activeTicket(tx, ticket)
		if err != nil {
			return a, err
		}
		var details string
		var taken, replaced bool
		var before int
		err = tx.QueryRow(`SELECT details,EXISTS(SELECT 1 FROM attempts a WHERE ticket=?1 AND attempt=(SELECT max(attempt) FROM attempts WHERE ticket=?1) AND `+notTaken+`),(SELECT count(*) FROM attempts WHERE ticket=?1),ticket IN `+superseded+` FROM tickets WHERE ticket=?1`, ticket).Scan(&details, &taken, &before, &replaced)
		if errors.Is(err, sql.ErrNoRows) {
			return a, ErrAuthority // Nobody ordered it.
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
		if before != 0 { // What it needs was there at its first start.
			a.Number = before
			a.Earlier, err = list(tx, func(r *sql.Rows, e *Earlier) error { return r.Scan(&e.Worktree, &e.Reason) },
				`SELECT coalesce(root,''),reason FROM taken LEFT JOIN targets USING(ticket,attempt) WHERE ticket=? ORDER BY attempt`, ticket)
		} else if replaced || revision != a.Order.Revision {
			err = ErrStale
		}
		if err != nil {
			return a, err
		}
	}
	charged, err := taken(tx)
	if err != nil {
		return a, err
	}
	if charged >= slots {
		return a, ErrCapacity
	}
	a.Attempt = Attempt{ticket, a.Number + 1}
	a.Started = now()
	a.launch = &launchClaim{a.Attempt, a.Started}
	_, err = tx.Exec(`INSERT INTO attempts(ticket,attempt,started) VALUES(?,?,?)`, ticket, a.Number, a.Started)
	return a, err
}

func prerequisites(tx *sql.Tx, o Order) error {
	for _, dep := range o.Requires {
		var ready bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=? AND completed IS NOT NULL)`, dep).Scan(&ready); err != nil {
			return err
		}
		if !ready {
			return unmet{NeedsTicket, dep, dep}
		}
	}
	for _, ref := range o.RequiresStages {
		if err := stageOnMain(tx, ref); err != nil {
			return err
		}
	}
	return nil
}

// taken counts the implementer places in use.
func taken(tx *sql.Tx) (n int, err error) {
	err = tx.QueryRow(`SELECT COUNT(*) FROM attempts a WHERE submission IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn) AND ` + notTaken).Scan(&n)
	return n, err
}

// MayRun rechecks an existing assignment immediately before launch or wake.
func (s *Store) MayRun(a Attempt) error {
	return s.change(func(tx *sql.Tx) error {
		if err := stillIts(tx, a); err != nil {
			return err
		}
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
		return nil
	})
}
