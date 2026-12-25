package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A row for each try to get a commit to main, also a refused one. While it
// waits, outcome is null, and result says why once somebody has looked at it.
// joined is noted from before the check until the try has ended: the version that
// is checked, the same one for all changes that are merged together.
const mergeSchema = `
CREATE TABLE IF NOT EXISTS merges (
 id INTEGER PRIMARY KEY, who TEXT NOT NULL, ticket TEXT, attempt INTEGER, revision TEXT NOT NULL,
 report TEXT NOT NULL, files TEXT NOT NULL, submitted TEXT NOT NULL,
 joined TEXT, outcome TEXT CHECK(outcome IN ('merged','refused')), result TEXT, ended TEXT,
 FOREIGN KEY(ticket,attempt) REFERENCES attempts(ticket,attempt)
);`

const (
	Merged      = "merged"
	NotMerged   = "refused"
	StillWaits  = "waiting"
	mergeFields = `SELECT id,who,coalesce(ticket,''),coalesce(attempt,0),revision,report,files,submitted,coalesce(joined,''),result FROM merges `
)

// Outside is who submitted a commit if it was no agent of the project. Earlier
// builds wrote it for every commit without a ticket.
const Outside = "outside"

// Merge is a commit on its way to main. One from outside has no ticket.
type Merge struct {
	ID int64
	Attempt
	Who, Revision, Files, Submitted, Joined string
	Report                                  Report
	Answer                                  *MergeAnswer
}

// MergeAnswer is what whoever submitted gets to read.
type MergeAnswer struct {
	Outcome, Commit string
	Main            string             `json:",omitempty"` // the version on main that has it; after a conflict or a failed check, the one it was tried with
	Reason          string             `json:",omitempty"`
	Conflicts       []string           `json:",omitempty"`
	Failed          []FailedCheck      `json:",omitempty"`
	Seconds         map[string]float64 `json:",omitempty"` // of each check that ran
	Began           time.Time          `json:",omitzero"`  // its last try; before that it waited. Not known if it was found on main, or for one of an earlier build
}

type FailedCheck struct{ Check, Output, Last string }

// ErrReplaced says that another commit took this one's place in line.
var ErrReplaced = errors.New("another commit was submitted instead")

func readMerge(q queryer, where string, args ...any) (*Merge, error) {
	m, err := scanMerge(q.QueryRow(mergeFields+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

func scanMerge(row interface{ Scan(...any) error }) (*Merge, error) {
	var m Merge
	var report string
	var result sql.NullString
	err := row.Scan(&m.ID, &m.Who, &m.Ticket, &m.Number, &m.Revision, &report, &m.Files, &m.Submitted, &m.Joined, &result)
	if err == nil {
		err = json.Unmarshal([]byte(report), &m.Report)
	}
	if err == nil && result.Valid {
		err = json.Unmarshal([]byte(result.String), &m.Answer)
	}
	return &m, err
}

// Submit puts a commit in line. The same one again goes on with its row, and
// is a new try if it was refused. Another commit of the ticket takes the place
// of one that waits. If that one is just being merged, or is merged, it counts,
// and Submit returns it instead.
func (s *Store) Submit(m Merge) (*Merge, error) {
	var row *Merge
	err := s.change(func(tx *sql.Tx) error {
		var err error
		if m.Ticket == "" {
			row, err = readMerge(tx, `WHERE ticket IS NULL AND revision=? ORDER BY id DESC LIMIT 1`, m.Revision)
		} else if err = stillIts(tx, m.Attempt); err == nil {
			row, err = readMerge(tx, `WHERE ticket=? AND attempt=? ORDER BY id DESC LIMIT 1`, m.Ticket, m.Number)
		}
		if err != nil || row != nil && (row.Joined != "" || row.Answer != nil && row.Answer.Outcome == Merged) {
			return err
		}
		report, err := json.Marshal(m.Report)
		if err != nil {
			return err
		}
		if row != nil && (row.Answer == nil || row.Answer.Outcome == StillWaits) {
			since := row.Submitted // The same commit has been in line since then.
			if row.Revision != m.Revision {
				since = now()
			}
			_, err = tx.Exec(`UPDATE merges SET who=?,revision=?,report=?,files=?,submitted=?,result=NULL WHERE id=?`, m.Who, m.Revision, string(report), m.Files, since, row.ID)
		} else {
			if m.Ticket != "" {
				if prior, err := receipt(tx, m.Attempt); err != nil {
					return err
				} else if prior != nil {
					return ErrOwned
				}
			}
			res, e := tx.Exec(`INSERT INTO merges(who,ticket,attempt,revision,report,files,submitted) VALUES(?,nullif(?,''),nullif(?,0),?,?,?,?)`, m.Who, m.Ticket, m.Number, m.Revision, string(report), m.Files, now())
			if e != nil {
				return e
			}
			row = new(Merge)
			row.ID, err = res.LastInsertId()
		}
		if err != nil {
			return err
		}
		row, err = readMerge(tx, `WHERE id=?`, row.ID)
		return err
	})
	return row, err
}

func (s *Store) Merge(id int64) (*Merge, error) { return readMerge(s.db, `WHERE id=?`, id) }

// MergedAs is the try that published this version of main, or 0. Of several
// changes it is the last, whose folder has the output, also if it is not
// recorded yet.
func (s *Store) MergedAs(version string) (id int64, err error) {
	err = s.db.QueryRow(`SELECT coalesce(max(id),0) FROM merges WHERE joined=?`, version).Scan(&id)
	return id, err
}

// Slow says that the last ten merges took longer than the budget in the middle,
// how long, and what a notice of it is about. It says so until somebody was
// told since they became slow. All times are in seconds, from submission to main,
// but itself is the middle of the same ten from the beginning of the last try. It
// is nil if that is not known for one of them.
// It asks for the budget only when there are ten.
func (s *Store) Slow(budget func() (float64, error)) (about string, middle, allowed float64, itself *float64, err error) {
	rows, err := s.db.Query(`SELECT ended,(julianday(ended)-julianday(submitted))*86400,(julianday(ended)-julianday(json_extract(result,'$.Began')))*86400 FROM merges WHERE outcome='merged' ORDER BY julianday(ended) DESC,id DESC`)
	if err != nil {
		return "", 0, 0, nil, err
	}
	defer rows.Close()
	var ends []string
	var took, tries []float64
	since := ""
	for rows.Next() { // Back to the merge that made them slow.
		var end string
		var seconds float64
		var try sql.NullFloat64
		if err = rows.Scan(&end, &seconds, &try); err != nil {
			return "", 0, 0, nil, err
		}
		if try.Valid {
			tries = append(tries, try.Float64)
		}
		if ends, took = append(ends, end), append(took, seconds); len(took) < 10 {
			continue
		} else if len(took) == 10 {
			if allowed, err = budget(); err != nil {
				return "", 0, 0, nil, err
			}
		}
		now := middleOfTen(took[len(took)-10:])
		if now <= allowed {
			break
		}
		if since == "" {
			middle = now
			if len(tries) == 10 {
				of := middleOfTen(tries)
				itself = &of
			}
		}
		since = ends[len(ends)-10]
	}
	if err = errors.Join(rows.Err(), rows.Close()); since == "" || err != nil {
		return "", 0, 0, nil, err
	}
	var told bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE about LIKE 'slow %' AND julianday(sent)>=julianday(?))`, since).Scan(&told)
	if told || err != nil {
		return "", 0, 0, nil, err
	}
	return "slow " + since, middle, allowed, itself, nil
}

func middleOfTen(seconds []float64) float64 {
	ten := slices.Sorted(slices.Values(seconds))
	return (ten[4] + ten[5]) / 2
}

// InLine has the commits in line that nobody has looked at yet, the oldest first.
func (s *Store) InLine() (result []Merge, err error) {
	rows, err := s.db.Query(mergeFields + `WHERE outcome IS NULL AND result IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMerge(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *m)
	}
	return result, rows.Err()
}

// MergeDue says that a commit in line should be looked at now or again. What
// only waits for the end of a pause is not due.
func (s *Store) MergeDue() (due bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM merges,project_control WHERE outcome IS NULL AND (result IS NULL OR ticket IS NULL OR NOT paused))`).Scan(&due)
	return due, err
}

// RetryMerges has every waiting commit looked at again.
func (s *Store) RetryMerges() error {
	_, err := s.db.Exec(`UPDATE merges SET result=NULL WHERE outcome IS NULL AND result IS NOT NULL`)
	return nameFullDisk(s.project, err)
}

// MayMerge asks whether the ticket still allows it. ErrPaused and ErrHalted
// mean not now, any other refusal means never. A commit without a ticket needs
// no permission, so that a project can be repaired during a pause.
func (s *Store) MayMerge(m Merge) error {
	return s.change(func(tx *sql.Tx) error { return mayMerge(tx, m) })
}

func mayMerge(tx *sql.Tx, m Merge) error {
	if m.Ticket == "" {
		return nil
	}
	if err := stillIts(tx, m.Attempt); err != nil {
		return err
	}
	_, err := activeTicket(tx, m.Ticket)
	return err
}

// NoteJoined records the commit that main is about to become. From here to the
// end of the try the ticket cannot be taken away.
func (s *Store) NoteJoined(m Merge, joined string) error {
	return s.change(func(tx *sql.Tx) error {
		if err := mayMerge(tx, m); err != nil {
			return err
		}
		return one(tx.Exec(`UPDATE merges SET joined=? WHERE id=? AND revision=? AND outcome IS NULL`, joined, m.ID, m.Revision))
	})
}

// EndTry records why a commit is not merged, now or at all.
func (s *Store) EndTry(m Merge, a MergeAnswer) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if a.Outcome == StillWaits {
		return nameFullDisk(s.project, one(s.db.Exec(`UPDATE merges SET joined=NULL,result=? WHERE id=? AND revision=? AND outcome IS NULL`, string(data), m.ID, m.Revision)))
	}
	return nameFullDisk(s.project, one(s.db.Exec(`UPDATE merges SET joined=NULL,result=?,outcome=?,ended=? WHERE id=? AND revision=? AND outcome IS NULL`, string(data), NotMerged, now(), m.ID, m.Revision)))
}

func one(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrReplaced
	}
	return err
}

// RecordMerge follows the moved main, also during a pause. The attempt, its
// landing and the completion get the rows that a merge has always had.
func (s *Store) RecordMerge(m Merge, a MergeAnswer, base, evidence string) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.change(func(tx *sql.Tx) error {
		ended := now()
		if err := one(tx.Exec(`UPDATE merges SET outcome=?,result=?,ended=? WHERE id=? AND revision=? AND outcome IS NULL`, Merged, string(data), ended, m.ID, m.Revision)); err != nil || m.Ticket == "" {
			return err
		}
		sub, err := json.Marshal(Receipt{Submission: Submission{Attempt: m.Attempt, Revision: m.Revision, Report: m.Report}, Files: m.Files})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE attempts SET submission=?,submitted=? WHERE ticket=? AND attempt=?`, string(sub), m.Submitted, m.Ticket, m.Number); err != nil {
			return err
		}
		id := fmt.Sprintf("merge-%d", m.ID)
		seen, err := json.Marshal(Observation{Base: base, QueueID: id, Combined: a.Main, Evidence: evidence})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO landings(ticket,attempt,stream,started,observation,observed) VALUES(?,?,?,?,?,?)`, m.Ticket, m.Number, id, m.Submitted, string(seen), ended); err != nil {
			return err
		}
		if err = complete(tx, m.Attempt, "on main at "+a.Main); err != nil {
			return err
		}
		return reviewDirect(tx, m.Ticket, a.Main)
	})
}

// Blank says that a report has no text.
func (r Report) Blank() bool {
	return strings.TrimSpace(string(r.Changes+r.Verification+r.Tests+r.Refactoring+r.Limits+r.OpenIssues)) == ""
}
