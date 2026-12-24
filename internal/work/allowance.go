package work

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gui2/internal/project"
)

// The go-ahead for production and the number of implementers are separate
// decisions. No number yet is not zero, but nothing starts in either case.
const allowanceSchema = `
CREATE TABLE IF NOT EXISTS production_allowance (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1) REFERENCES production_entry(singleton),
 decision TEXT NOT NULL, slots INTEGER NOT NULL CHECK(slots>=0)
);`

// Each change of the pause or of the number of implementers, for looking back.
// What holds now is only in the two tables that are overwritten. The first row
// is what held when the table was made, so nobody changed it. slots is null
// until a number is set.
const productionChangeSchema = `
CREATE TABLE IF NOT EXISTS production_changes (
 recorded TEXT NOT NULL, paused INTEGER NOT NULL, slots INTEGER, home TEXT, session TEXT
);
INSERT INTO production_changes(recorded,paused,slots) SELECT strftime('%Y-%m-%dT%H:%M:%fZ','now'),paused,(SELECT slots FROM production_allowance)
 FROM project_control WHERE NOT EXISTS(SELECT 1 FROM production_changes);`

// SetAllowance records how many implementers may work at once in a particular
// authorized project, and the decision behind it. A later number replaces it.
// Fewer slots end no work under way; nothing new starts until there is room.
func (s *Store) SetAllowance(manager project.Session, decision string, slots int) error {
	decision = strings.TrimSpace(decision)
	if manager != s.project.Manager {
		return ErrAuthority
	}
	if decision == "" || slots < 0 {
		return errors.New("a number of implementers and the decision it rests on required")
	}
	return s.change(func(tx *sql.Tx) error {
		if e, err := entry(tx, manager); err != nil {
			return err
		} else if e == nil {
			return fmt.Errorf("%w: production has not begun, gui2 production begin comes first", ErrAuthority)
		}
		if _, err := tx.Exec(`INSERT INTO production_changes SELECT ?1,paused,?2,?3,?4 FROM project_control
 WHERE (SELECT slots FROM production_allowance) IS NOT ?2`, now(), slots, manager.Home, manager.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO production_allowance(singleton,decision,slots) VALUES(1,?1,?2)
 ON CONFLICT DO UPDATE SET decision=?1,slots=?2 WHERE decision<>?1 OR slots<>?2`, decision, slots)
		return err
	})
}

// ProductionChange is one change of the pause or of the number of implementers,
// with both after it. What held before the first one is not known.
type ProductionChange struct {
	When   time.Time
	Paused bool
	Slots  int // 0 also before a number was set: nobody may start
}

func (s *Store) ProductionChanges() ([]ProductionChange, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return list(tx, func(r *sql.Rows, c *ProductionChange) error { return r.Scan(moment{&c.When}, &c.Paused, &c.Slots) },
		`SELECT recorded,paused,coalesce(slots,0) FROM production_changes ORDER BY rowid`)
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
