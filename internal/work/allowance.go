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

// SetAllowance records how many implementers may work at once in a particular
// authorized project, and the decision behind it. A later number replaces it.
// Fewer slots end no work under way; nothing new starts until there is room.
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
		_, err = tx.Exec(`INSERT INTO production_allowance(singleton,decision,slots) VALUES(1,?1,?2)
 ON CONFLICT DO UPDATE SET decision=?1,slots=?2 WHERE decision<>?1 OR slots<>?2`, decision, slots)
		return err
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
