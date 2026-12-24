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

const (
	Pass    = "pass"
	Fail    = "fail"
	Unknown = "unknown" // it could not judge
)

// Trial is one run of a long test on a version of main.
type Trial struct {
	Test, Version, Began, Ended, Outcome string
	Folder                               string // has its output
}

func (s *Store) trials(where string, args ...any) ([]Trial, error) {
	rows, err := s.db.Query(`SELECT test,version,began,ended,outcome,folder FROM trials t `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Trial
	for rows.Next() {
		var t Trial
		if err = rows.Scan(&t.Test, &t.Version, &t.Began, &t.Ended, &t.Outcome, &t.Folder); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

// Trials lists every run, the oldest first.
func (s *Store) Trials() ([]Trial, error) { return s.trials(`ORDER BY rowid`) }

// LastTrial is the last run of a test, or nil.
func (s *Store) LastTrial(test string) (*Trial, error) {
	return first(s.trials(`WHERE test=? ORDER BY rowid DESC LIMIT 1`, test))
}

// PassBefore is the last pass of the same test before this run, or nil.
func (s *Store) PassBefore(t Trial) (*Trial, error) {
	return first(s.trials(`WHERE test=?1 AND outcome='pass' AND rowid<(SELECT max(rowid) FROM trials WHERE test=?1 AND version=?2) ORDER BY rowid DESC LIMIT 1`, t.Test, t.Version))
}

// Good says whether every marked test has passed on this version, and the last
// judgment of no other test is a failure. tests says of each if it is marked.
func (s *Store) Good(version string, tests map[string]bool) (bool, error) {
	for test, marked := range tests {
		where := `WHERE test=? AND outcome!='unknown' ORDER BY rowid DESC LIMIT 1`
		args := []any{test}
		if marked {
			where, args = `WHERE test=? AND version=? AND outcome='pass'`, append(args, version)
		}
		last, err := first(s.trials(where, args...))
		if err != nil || marked && last == nil || last != nil && last.Outcome == Fail {
			return false, err
		}
	}
	return true, nil
}

func first(found []Trial, err error) (*Trial, error) {
	if len(found) == 0 {
		return nil, err
	}
	return &found[0], err
}

func (s *Store) RecordTrial(t Trial) error {
	_, err := s.db.Exec(`INSERT INTO trials(test,version,began,ended,outcome,folder) VALUES(?,?,?,?,?,?)`, t.Test, t.Version, t.Began, t.Ended, t.Outcome, t.Folder)
	return nameFullDisk(s.project, err)
}

// About names a failure in the notice of it.
func (t Trial) About() string { return "trial " + t.Test + " " + t.Version }

// UntoldFailures lists the failed runs that nobody was told of. It does not ask
// who was told: whoever takes over the long tests does not hear of old ones.
func (s *Store) UntoldFailures() ([]Trial, error) {
	return s.trials(`WHERE outcome='fail' AND NOT EXISTS(SELECT 1 FROM messages WHERE about='trial '||t.test||' '||t.version) ORDER BY rowid`)
}

// UntoldUse is the run that put the version with this short commit into use, or
// nil if there is none or somebody was told that the version was turned back.
func (s *Store) UntoldUse(commit string) (*Trial, error) {
	return first(s.trials(`WHERE test='use' AND outcome='pass' AND substr(version,1,12)=? AND NOT EXISTS(SELECT 1 FROM messages WHERE about='trial '||t.test||' '||t.version) ORDER BY rowid DESC LIMIT 1`, commit))
}

// NewInUse lists the versions that came into use since somebody was last told of
// them, or ever, and says since when. It lists none within a day of that message.
func (s *Store) NewInUse() (since string, used []Trial, err error) {
	err = s.db.QueryRow(`SELECT coalesce((SELECT sent FROM messages WHERE about LIKE 'into use %' ORDER BY id DESC LIMIT 1),
 (SELECT ended FROM trials WHERE test='use' AND outcome='pass' ORDER BY rowid LIMIT 1),'')`).Scan(&since)
	if err == nil {
		used, err = s.trials(`WHERE test='use' AND outcome='pass' AND julianday(ended)>=julianday(?)
 AND NOT EXISTS(SELECT 1 FROM messages WHERE about LIKE 'into use %' AND julianday(sent)>julianday('now')-1) GROUP BY version ORDER BY min(rowid)`, since)
	}
	return since, used, err
}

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
