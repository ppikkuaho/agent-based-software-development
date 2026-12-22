package work

import (
	"database/sql"
	"errors"
	"strings"

	"gui2/internal/project"
)

// The project authorization, resource allowance and any assisted trial
// grant are separate facts. Absence of a normal allowance is not zero or
// permission to borrow the prepared trial's slots.
const allowanceSchema = `
CREATE TABLE IF NOT EXISTS production_allowance (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1) REFERENCES production_entry(singleton),
 decision TEXT NOT NULL, slots INTEGER NOT NULL CHECK(slots>=0)
);`

// SetAllowance records the initial explicit allowance for a particular
// authorized project. It is not a public activation or a way to increase it.
func (s *Store) SetAllowance(manager project.Session, approved Entry, decision string, slots int) error {
	decision = strings.TrimSpace(decision)
	if manager != s.project.Manager || decision == "" || slots < 0 {
		return ErrAuthority
	}
	return s.change(func(tx *sql.Tx) error {
		e, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if e == nil || *e != approved {
			return ErrAuthority
		}
		var trial string
		err = tx.QueryRow(`SELECT decision FROM authority`).Scan(&trial)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if decision == strings.TrimSpace(trial) {
			return ErrAuthority
		}
		_, err = tx.Exec(`INSERT INTO production_allowance(singleton,decision,slots) VALUES(1,?,?) ON CONFLICT DO NOTHING`, decision, slots)
		if err != nil {
			return err
		}
		var same bool
		if err = tx.QueryRow(`SELECT decision=? AND slots=? FROM production_allowance`, decision, slots).Scan(&same); err != nil {
			return err
		}
		if !same {
			return ErrChanged
		}
		return nil
	})
}

func productionRoom(tx *sql.Tx) (int, error) {
	var slots int
	var paused bool
	err := tx.QueryRow(`SELECT slots,paused FROM production_allowance JOIN project_control USING(singleton)`).Scan(&slots, &paused)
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
