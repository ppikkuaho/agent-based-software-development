package work

import (
	"context"
	"database/sql"
	"errors"

	"gui2/internal/project"
)

// ordinary tickets come from the planner or from a coordinator's fix order.
// Prepared trial tickets are delivered by hand and never continue by themselves.
const ordinary = `(SELECT ticket FROM normal_claims UNION ALL SELECT ticket FROM finding_fixes)`

// Unfinished returns the latest attempt of each ordinary ticket still under
// way: assigned, being landed, or refused and not yet returned.
func (s *Store) Unfinished() ([]Outstanding, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return underWay(tx)
}

func underWay(tx *sql.Tx) ([]Outstanding, error) {
	return unfinished(tx, map[string]bool{"landings": true, "waits": true, "taken": true}, `AND ticket IN `+ordinary+` AND ticket NOT IN (SELECT ticket FROM withdrawn)`)
}

// Refused says that a claim was considered and is not allowed now.
func Refused(err error) bool {
	for _, known := range []error{ErrOwned, ErrDependency, ErrCapacity, ErrStale, ErrPaused, ErrAuthority, ErrReserved, ErrDesignerBusy} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// Supply is what the recorded orders are good for now. Ready can be claimed
// together, oldest first. More wait only for a free slot. Stale name tickets
// whose order no longer fits what it was made from.
type Supply struct {
	Ready []DetailReceipt
	More  int
	Stale []string
}

// Key names one start of an order. A reassigned ticket gets another.
func (r DetailReceipt) Key() string { return r.Ticket + " " + r.Recorded }

// Ready sorts the orders that nobody has started, leaving out the keys in skip.
func (s *Store) Ready(skip map[string]bool) (supply Supply, problem error) {
	claims, err := s.tryClaims(skip)
	if err != nil {
		return Supply{}, err
	}
	for _, c := range claims {
		switch {
		case c.refusal == nil:
			supply.Ready = append(supply.Ready, c.DetailReceipt)
		case errors.Is(c.refusal, ErrCapacity): // the last thing a claim checks
			supply.More++
		case errors.Is(c.refusal, ErrStale):
			supply.Stale = append(supply.Stale, c.Ticket)
		case !Refused(c.refusal):
			problem = errors.Join(problem, c.refusal)
		}
	}
	return supply, problem
}

// triedClaim is an order that nobody has started, and why it cannot start now.
// That of a ticket that was taken from its implementer has no revision.
type triedClaim struct {
	DetailReceipt
	correction bool
	order      *normalOrder
	refusal    error
}

// tryClaims makes the real claims, oldest first, and takes them all back, so
// that no rule has a second version here. Each one counts for those after it.
// Each order is claimed again when it starts.
func (s *Store) tryClaims(skip map[string]bool) ([]triedClaim, error) {
	rows, err := s.db.Query(`SELECT * FROM (SELECT ticket,revision,recorded,0 FROM ticket_details d
  WHERE rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets)
 UNION ALL SELECT ticket,revision,ordered,1 FROM finding_fixes JOIN tickets USING(ticket) WHERE ticket NOT IN (SELECT ticket FROM attempts) AND ticket NOT IN ` + superseded + `
 UNION ALL SELECT a.ticket,'',k.recorded,a.ticket IN (SELECT ticket FROM finding_fixes) FROM taken k JOIN attempts a USING(ticket,attempt) JOIN tickets USING(ticket)
  WHERE completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn) AND attempt=(SELECT max(attempt) FROM attempts WHERE ticket=a.ticket))
 ORDER BY julianday(recorded)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []triedClaim
	for rows.Next() {
		var c triedClaim
		if err = rows.Scan(&c.Ticket, &c.Revision, &c.Recorded, &c.correction); err != nil {
			return nil, err
		}
		if !skip[c.Key()] {
			found = append(found, c)
		}
	}
	if err = rows.Err(); err != nil || len(found) == 0 {
		return nil, err
	}
	for i := range found {
		// Orders are rebuilt from retained files before the write lock.
		found[i].order, found[i].refusal = s.unstartedOrder(found[i].Ticket, found[i].Revision)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i := range found {
		c := &found[i]
		if c.refusal != nil {
			continue
		}
		if _, err = tx.Exec(`SAVEPOINT claim`); err != nil {
			return nil, err
		}
		if _, c.refusal = take(tx, c.order, c.Ticket, c.Revision); c.refusal == nil {
			continue
		}
		if _, err = tx.Exec(`ROLLBACK TO claim`); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// Coordinator is the project's coordinator once its session is known.
func (s *Store) Coordinator() (*project.Session, error) {
	var ref project.Session
	err := s.db.QueryRow(`SELECT home,session FROM production_entry JOIN initial_launches ON job=coordinator WHERE session IS NOT NULL`).Scan(&ref.Home, &ref.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &ref, err
}

func (s *Store) Paused() (paused bool, err error) {
	err = s.db.QueryRow(`SELECT paused FROM project_control`).Scan(&paused)
	return paused, err
}

// Commits returns a reading that differs once anyone has recorded a change.
func (s *Store) Commits() (func() (int64, error), error) {
	conn, err := s.db.Conn(context.Background()) // SQLite counts for each connection.
	return func() (n int64, err error) {
		err = conn.QueryRowContext(context.Background(), `PRAGMA data_version`).Scan(&n)
		return n, err
	}, err
}

// Attempts counts those of a ticket, also of implementers it was taken from.
func (s *Store) Attempts(ticket string) (n int, err error) {
	err = s.db.QueryRow(`SELECT count(*) FROM attempts WHERE ticket=?`, ticket).Scan(&n)
	return n, err
}
