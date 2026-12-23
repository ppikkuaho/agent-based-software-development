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
	return unfinished(tx, map[string]bool{"landings": true, "waits": true}, `AND ticket IN `+ordinary+` AND ticket NOT IN (SELECT ticket FROM withdrawn)`)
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

// Ready sorts the orders that nobody has started, leaving out those in skip.
// It makes the real claims and takes them all back, so that no rule has a
// second version here. Each order is claimed again when it starts.
func (s *Store) Ready(skip map[string]bool) (supply Supply, problem error) {
	rows, err := s.db.Query(`SELECT * FROM (SELECT ticket,revision,recorded FROM ticket_details d
  WHERE rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets)
 UNION ALL SELECT ticket,revision,ordered FROM finding_fixes JOIN tickets USING(ticket) WHERE ticket NOT IN (SELECT ticket FROM attempts))
 ORDER BY julianday(recorded)`)
	if err != nil {
		return Supply{}, err
	}
	defer rows.Close()
	type candidate struct {
		DetailReceipt
		order *normalOrder
	}
	var found []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.Ticket, &c.Revision, &c.Recorded); err != nil {
			return Supply{}, err
		}
		if !skip[c.Ticket] {
			found = append(found, c)
		}
	}
	if err = rows.Err(); err != nil || len(found) == 0 {
		return Supply{}, err
	}
	for i := range found {
		// Orders are rebuilt from retained files before the write lock.
		if found[i].order, err = s.normalOrder(found[i].Ticket, found[i].Revision); err != nil {
			if errors.Is(err, ErrStale) {
				supply.Stale = append(supply.Stale, found[i].Ticket)
			} else if !Refused(err) {
				problem = errors.Join(problem, err)
			}
			found[i].Ticket = ""
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Supply{}, err
	}
	defer tx.Rollback()
	for _, c := range found {
		if c.Ticket == "" {
			continue
		}
		if _, err = tx.Exec(`SAVEPOINT claim`); err != nil {
			return Supply{}, err
		}
		_, err = take(tx, c.order, c.Ticket, c.Revision)
		if err == nil {
			supply.Ready = append(supply.Ready, c.DetailReceipt)
			continue
		}
		if errors.Is(err, ErrCapacity) { // the last thing a claim checks
			supply.More++
		} else if errors.Is(err, ErrStale) {
			supply.Stale = append(supply.Stale, c.Ticket)
		} else if !Refused(err) {
			problem = errors.Join(problem, err)
		}
		if _, err = tx.Exec(`ROLLBACK TO claim`); err != nil {
			return Supply{}, err
		}
	}
	return supply, problem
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

// Started says that the job has a launch that was not taken back.
func (s *Store) Started(job string) (started bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND not_started IS NULL)`, job).Scan(&started)
	return started, err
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
