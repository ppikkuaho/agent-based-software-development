package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
// is from then on, empty if that ends it, and whether it waits for the manager
// from then on when it needs a decision. One that is not here is an error.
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

// managersFinding is true, in a query, if the finding of decision d waits for
// the manager when it needs a decision. Both can decide about it all the same.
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

// latestDecision is sql.ErrNoRows if nobody has decided about the finding.
func latestDecision(tx *sql.Tx, ref FindingRef) (FindingReceipt, error) {
	return scanDecision(tx.QueryRow(decisionsQuery+` WHERE report=? AND number=? ORDER BY rowid DESC LIMIT 1`, ref.Report, ref.Number))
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

// The manager and the coordinator can both decide about any finding, also during
// a pause. A correction that has started goes on all the same. No disposition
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
	case manager && outcome.managers:
		return FindingReceipt{}, errors.New("only the coordinator refers a finding, and it refers to the manager. Decide with another disposition")
	}
	ref, err := s.retainDecision(actor, d)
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
		previous, err := latestDecision(tx, d.FindingRef)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if d.Previous != previous.Revision {
			return fmt.Errorf("Previous has to name the latest decision on this finding (empty if there is none), which is %q: %s", previous.Revision, previous.Disposition)
		}
		result, err = recordDecision(tx, actor, ref, d)
		return err
	})
	if err != nil {
		return FindingReceipt{}, err
	}
	return result, nil
}

func (s *Store) retainDecision(actor project.Session, d FindingDecision) (string, error) {
	data, err := json.Marshal(struct {
		FindingDecision
		DecidedBy string
		Manager   bool
	}{d, actor.ID, actor == s.project.Manager})
	if err != nil {
		return "", err
	}
	return s.project.Retain(string(data))
}

func recordDecision(tx *sql.Tx, actor project.Session, ref string, d FindingDecision) (FindingReceipt, error) {
	r := FindingReceipt{FindingRef: d.FindingRef, Revision: ref, Previous: d.Previous, Disposition: d.Disposition, DecidedBy: actor.ID, Recorded: now()}
	_, err := tx.Exec(`INSERT INTO finding_decisions(revision,report,number,previous,disposition,decided_by,recorded) VALUES(?,?,?,?,?,?,?)`, ref, d.Report, d.Number, d.Previous, d.Disposition, actor.ID, r.Recorded)
	return r, err
}
