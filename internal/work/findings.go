package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"gui2/internal/project"
)

// A finding belongs to one immutable independent report. Number is its
// one-based position there, not a project-wide counter or a ticket ID.
type FindingRef struct {
	Report string
	Number int
}

type FindingDecision struct {
	FindingRef
	Previous, Disposition, Reason, ClosingCondition string
}

// What each outcome means for its finding is said here only: where the finding
// is from then on, empty if that ends it, and whether it is the manager's from
// then on, whatever is decided later. One that is not here is an error.
var outcomes = map[string]struct {
	state    string
	managers bool
}{
	"dismiss": {}, "defer": {}, "close": {},
	"investigate": {state: FindingInvestigated},
	"refer":       {state: FindingReferred, managers: true},
	"correct":     {state: untilMet},
}

const untilMet = "open until the recheck meets the condition"

var errOutcome = errors.New("unknown finding disposition")

// managersFinding is true, in a query, if the finding of decision d is the manager's.
var managersFinding = func() string {
	var theirs []string
	for name, o := range outcomes {
		if o.managers {
			theirs = append(theirs, "'"+name+"'")
		}
	}
	return `EXISTS(SELECT 1 FROM finding_decisions o WHERE o.report=d.report AND o.number=d.number AND o.disposition IN (` + strings.Join(theirs, ",") + `))`
}()

type FindingStatus struct {
	FindingReceipt
	Fix *FixStatus `json:",omitempty"`
}

type FindingReceipt struct {
	FindingRef
	Revision, Previous, Disposition, DecidedBy, Recorded string
}

const findingSchema = `
CREATE TABLE IF NOT EXISTS finding_decisions (
 revision TEXT PRIMARY KEY NOT NULL, report TEXT NOT NULL REFERENCES review_reports(revision),
 number INTEGER NOT NULL CHECK(number>0), previous TEXT NOT NULL,
 disposition TEXT NOT NULL, decided_by TEXT NOT NULL, recorded TEXT NOT NULL,
 UNIQUE(report,number,previous)
);`

func (s *Store) finding(ref FindingRef) (ReviewReport, Finding, error) {
	var report ReviewReport
	raw, err := s.project.Revision(ref.Report)
	if err != nil {
		return report, Finding{}, err
	}
	if err = json.Unmarshal([]byte(raw), &report); err != nil {
		return report, Finding{}, err
	}
	if ref.Number < 1 || ref.Number > len(report.Findings) {
		return report, Finding{}, ErrStale
	}
	return report, report.Findings[ref.Number-1], nil
}

const decisionsQuery = `SELECT report,number,revision,previous,disposition,decided_by,recorded FROM finding_decisions`

func scanDecision(row interface{ Scan(...any) error }) (FindingReceipt, error) {
	var r FindingReceipt
	err := row.Scan(&r.Report, &r.Number, &r.Revision, &r.Previous, &r.Disposition, &r.DecidedBy, &r.Recorded)
	return r, err
}

func findingDecisions(tx *sql.Tx) ([]FindingStatus, error) {
	rows, err := tx.Query(decisionsQuery + ` ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var receipts []FindingStatus
	for rows.Next() {
		r, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		status := FindingStatus{FindingReceipt: r}
		if r.Disposition == "correct" {
			status.Fix, err = fixStatus(tx, r.Revision)
			if err != nil {
				return nil, err
			}
		}
		receipts = append(receipts, status)
	}
	return receipts, rows.Err()
}

// Routine decisions belong to the attached coordinator. A referral hands
// this finding, not the whole review, to the bound manager. No disposition
// changes an acceptance, grants scope or replaces the reviewer's evidence.
func (s *Store) DecideFinding(actor project.Session, d FindingDecision) (FindingReceipt, error) {
	manager := actor == s.project.Manager
	if !manager {
		if err := s.CheckCoordinator(actor); err != nil {
			return FindingReceipt{}, err
		}
	}
	if !completeRefs(d.Reason, d.Report) || d.Number < 1 {
		return FindingReceipt{}, errors.New("finding and reason required")
	}
	outcome, known := outcomes[d.Disposition]
	switch {
	case !known:
		return FindingReceipt{}, errOutcome
	case outcome.state == untilMet:
		if !completeRefs(d.ClosingCondition) {
			return FindingReceipt{}, errors.New("correction requires a closing condition")
		}
	case d.ClosingCondition != "" || manager && outcome.managers:
		return FindingReceipt{}, ErrChanged
	}
	data, err := json.Marshal(struct {
		FindingDecision
		DecidedBy string
		Manager   bool
	}{d, actor.ID, manager})
	if err != nil {
		return FindingReceipt{}, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return FindingReceipt{}, err
	}
	report, _, materialErr := s.finding(d.FindingRef)
	var result FindingReceipt
	err = s.change(func(tx *sql.Tx) error {
		if !manager {
			if err := coordinator(tx, actor); err != nil {
				return err
			}
		}
		prior, err := scanDecision(tx.QueryRow(decisionsQuery+` WHERE revision=?`, ref))
		if err == nil {
			result = prior
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if materialErr != nil {
			return materialErr
		}
		receipt, err := reviewReceipt(tx, report.Job)
		if err != nil {
			return err
		}
		if receipt == nil || receipt.Revision != d.Report {
			return ErrStale
		}
		previous, err := scanDecision(tx.QueryRow(decisionsQuery+` WHERE report=? AND number=? ORDER BY rowid DESC LIMIT 1`, d.Report, d.Number))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if d.Previous != previous.Revision {
			return ErrStale
		}
		if previous.Disposition == "correct" {
			fix, err := fixStatus(tx, previous.Revision)
			if err != nil {
				return err
			}
			// Superseding a live correction would invalidate its worker's
			// assignment. Once it is on main, or the manager has withdrawn it,
			// the decision belongs to the agents, even if no recheck comes.
			if fix != nil && fix.Started && fix.IntegratedVersion == "" {
				if gone, err := isWithdrawn(tx, fix.Ticket); err != nil || !gone {
					return errors.Join(ErrOwned, err)
				}
			}
		}
		var referred bool
		if err = tx.QueryRow(`SELECT `+managersFinding+` FROM (SELECT ? AS report,? AS number) d`, d.Report, d.Number).Scan(&referred); err != nil {
			return err
		}
		if manager != referred {
			return ErrAuthority
		}
		if _, err = productionRoom(tx); err != nil {
			return err
		}
		result = FindingReceipt{FindingRef: d.FindingRef, Revision: ref, Previous: d.Previous, Disposition: d.Disposition, DecidedBy: actor.ID, Recorded: now()}
		_, err = tx.Exec(`INSERT INTO finding_decisions(revision,report,number,previous,disposition,decided_by,recorded) VALUES(?,?,?,?,?,?,?)`, ref, d.Report, d.Number, d.Previous, d.Disposition, actor.ID, result.Recorded)
		return err
	})
	if err != nil {
		return FindingReceipt{}, err
	}
	return result, nil
}
