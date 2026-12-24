package work

import (
	"database/sql"
	"errors"

	"gui2/internal/project"
)

// A row for each run of a long test, written at its end. None says that one is
// running: whoever finds no row runs the test.
const trialSchema = `
CREATE TABLE IF NOT EXISTS trials (
 test TEXT NOT NULL, version TEXT NOT NULL, began TEXT NOT NULL, ended TEXT NOT NULL,
 outcome TEXT NOT NULL CHECK(outcome IN ('pass','fail','unknown')), folder TEXT NOT NULL
);`

// Tried says whether a long test has ever ended.
func (s *Store) Tried() (tried bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM trials)`).Scan(&tried)
	return tried, err
}

// TestEngineer is nil as long as there is none.
func (s *Store) TestEngineer() (*project.Session, error) {
	var ref project.Session
	err := s.db.QueryRow(`SELECT home,session FROM initial_launches WHERE job='test-engineer' AND session IS NOT NULL`).Scan(&ref.Home, &ref.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &ref, err
}
