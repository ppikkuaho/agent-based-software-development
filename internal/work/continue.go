package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// Unfinished returns the latest attempt of each ticket still under
// way.
func (s *Store) Unfinished() ([]Outstanding, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return underWay(tx)
}

func underWay(tx *sql.Tx) ([]Outstanding, error) {
	return unfinished(tx, ` AND ticket NOT IN (SELECT ticket FROM withdrawn)`)
}

// Refused says that a claim was considered and is not allowed now.
func Refused(err error) bool {
	for _, known := range []error{ErrOwned, ErrDependency, ErrCapacity, ErrStale, ErrPaused, ErrAuthority, ErrReserved} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// Supply is what the recorded orders are good for now. Ready can be claimed
// together, in the order of the line. More wait only for a free slot. Stale name tickets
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
	defer func() { problem = nameFullDisk(s.project, problem) }() // the claims are written, then taken back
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

// tryClaims makes the real claims, those that First named before all others by
// age, and takes them all back, so
// that no rule has a second version here. Each one counts for those after it.
// Each order is claimed again when it starts.
func (s *Store) tryClaims(skip map[string]bool) ([]triedClaim, error) {
	rows, err := s.db.Query(`SELECT * FROM (SELECT ticket,revision,recorded,0 FROM ticket_details d
  WHERE rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets UNION SELECT ticket FROM taken_back)
 UNION ALL SELECT ticket,revision,ordered,1 FROM finding_fixes JOIN tickets USING(ticket) WHERE ticket NOT IN (SELECT ticket FROM attempts) AND ticket NOT IN ` + superseded + `
 UNION ALL SELECT a.ticket,'',k.recorded,a.ticket IN (SELECT ticket FROM finding_fixes) FROM taken k JOIN attempts a USING(ticket,attempt) JOIN tickets USING(ticket)
  WHERE completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn) AND attempt=(SELECT max(attempt) FROM attempts WHERE ticket=a.ticket))
 ORDER BY (SELECT min(key) FROM json_each((SELECT tickets FROM first_lists ORDER BY rowid DESC LIMIT 1)) WHERE value=ticket) NULLS LAST,julianday(recorded)`)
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

// The newest list counts.
const firstSchema = `
CREATE TABLE IF NOT EXISTS first_lists (tickets TEXT NOT NULL, recorded TEXT NOT NULL);`

// Line is what waits, in the order in which it starts, and the names on the
// coordinator's list that nobody has ordered yet.
type Line struct {
	Orders  []OrderProgress
	NoOrder []string
}

// First puts these tickets first in the line, in this order. It holds up
// nobody: one that cannot start yet takes its place when it can.
func (s *Store) First(actor project.Session, tickets []string) (l Line, err error) {
	names, err := json.Marshal(tickets)
	if err != nil {
		return l, err
	}
	err = s.change(func(tx *sql.Tx) error {
		if err := coordinator(tx, actor); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO first_lists(tickets,recorded) VALUES(?,?)`, string(names), now())
		return err
	})
	if err != nil {
		return l, err
	}
	o, err := s.Orders()
	if err != nil {
		return l, err
	}
	l.Orders = o.Orders
	l.NoOrder, err = strs(s.db, `SELECT value FROM json_each(?) WHERE value NOT IN (SELECT ticket FROM ticket_details UNION SELECT ticket FROM finding_fixes) GROUP BY value ORDER BY min(key)`, string(names))
	return l, err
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
