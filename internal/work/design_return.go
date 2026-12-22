package work

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// A revision needs the original design release and the manager's exact
// return of the previous output. It does not reopen the architecture.
type DesignReturn struct{ Review, Output, Decision string }

type DesignRevision struct {
	DesignReturn
	Prior       DesignReceipt
	Started     string
	Replacement string `json:",omitempty"`
}

const designReturnSchema = `
CREATE TABLE IF NOT EXISTS design_returns (
 decision TEXT PRIMARY KEY NOT NULL REFERENCES planning_reviews(ref),
 review TEXT NOT NULL REFERENCES design_reviews(ref), output TEXT NOT NULL UNIQUE,
 prior TEXT NOT NULL, started TEXT NOT NULL, replacement TEXT UNIQUE
);
CREATE UNIQUE INDEX IF NOT EXISTS one_design_return ON design_returns(review) WHERE replacement IS NULL;`

func priorDesign(q queryer, review, output string) (DesignReceipt, error) {
	var data string
	err := q.QueryRow(`SELECT prior FROM design_returns WHERE review=? AND output=?`, review, output).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return DesignReceipt{}, nil
	}
	if err != nil {
		return DesignReceipt{}, err
	}
	var receipt DesignReceipt
	err = json.Unmarshal([]byte(data), &receipt)
	return receipt, err
}

// TakeDesignReturn is for the original session. It neither launches nor
// wakes one. Preserve the earlier receipt before charging the slot again.
func (s *Store) TakeDesignReturn(actor project.Session, ref DesignReturn) error {
	if !completeRefs(ref.Review, ref.Output, ref.Decision) {
		return ErrAttempt
	}
	old, err := designer(s.db, actor, ref.Review)
	if err != nil {
		return err
	}
	if old.Output != "" && old.Output != ref.Output {
		return ErrStale
	}
	decision, err := latestPlanning(s.db, ref.Output)
	if err != nil {
		return err
	}
	if decision == nil || decision.Decision != "return" || decision.Ref != ref.Decision {
		return ErrStale
	}
	// The output moves into history on claim. Select its immutable source
	// by the manager's decision so an exact retry sees the same assignment.
	var source DesignStart
	err = s.db.QueryRow(`SELECT s.revision,s.assignment,a.basis,s.review,s.started
 FROM planning_reviews r JOIN design_starts s ON s.review=r.source
 JOIN design_assignments a USING(revision,assignment)
 WHERE r.ref=? AND s.review=?`, ref.Decision, ref.Review).Scan(&source.Revision, &source.ID, &source.Basis, &source.Review, &source.Started)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrStale
	}
	if err != nil {
		return err
	}
	if _, err = s.planningMaterial(*decision, source); err != nil {
		return err
	}
	if _, err = s.project.Revision(ref.Decision); err != nil {
		return err
	}
	return s.change(func(tx *sql.Tx) error {
		var paused bool
		if err := tx.QueryRow(`SELECT paused FROM project_control`).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		receipt, err := designer(tx, actor, ref.Review)
		if err != nil {
			return err
		}
		if receipt.Output == "" {
			// Only acknowledge the same, still-current open return. A different
			// return, first start or superseded release cannot inherit this claim.
			var open bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM design_returns WHERE review=? AND output=? AND decision=? AND replacement IS NULL)`, ref.Review, ref.Output, ref.Decision).Scan(&open); err != nil {
				return err
			}
			if !open {
				return ErrStale
			}
			return checkDesignRelease(tx, source)
		}
		if receipt != old {
			return ErrStale
		}
		latest, err := latestPlanning(tx, ref.Output)
		if err != nil {
			return err
		}
		if latest == nil || *latest != *decision {
			return ErrStale
		}
		if err = checkPlanningSource(tx, *decision, source); err != nil {
			return err
		}
		active, err := activeDesign(tx)
		if err != nil {
			return err
		}
		if active != nil {
			return ErrDesignerBusy
		}
		_, err = tx.Exec(`INSERT INTO design_returns(decision,review,output,prior,started)
   SELECT ?,review,?,finished,? FROM design_starts WHERE review=? AND finished IS NOT NULL`, ref.Decision, ref.Output, now(), ref.Review)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE design_starts SET finished=NULL WHERE review=?`, ref.Review)
		return err
	})
}

// A changed link by itself is not a correction. Read content outside the
// transaction. Exact replays are reconciled before consuming an open return.
func (s *Store) revisedContent(d FunctionalDesign) error {
	if d.Return == nil {
		return nil
	}
	if d.Return.Review != d.Review || !completeRefs(d.Return.Output, d.Return.Decision) {
		return ErrAttempt
	}
	text, err := s.project.Revision(d.Return.Output)
	if err != nil {
		return err
	}
	var previous FunctionalDesign
	if err = json.Unmarshal([]byte(text), &previous); err != nil {
		return err
	}
	d.Return, previous.Return = nil, nil
	prior, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	next, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if previous.Review != d.Review || bytes.Equal(prior, next) {
		return ErrChanged
	}
	return nil
}

func finishReturn(tx *sql.Tx, d FunctionalDesign, output string) error {
	var old, decision string
	err := tx.QueryRow(`SELECT output,decision FROM design_returns WHERE review=? AND replacement IS NULL`, d.Review).Scan(&old, &decision)
	if errors.Is(err, sql.ErrNoRows) {
		if d.Return != nil {
			return ErrStale
		}
		return nil
	}
	if err != nil {
		return err
	}
	if d.Return == nil || d.Return.Output != old || d.Return.Decision != decision || d.Return.Review != d.Review {
		return ErrStale
	}
	_, err = tx.Exec(`UPDATE design_returns SET replacement=? WHERE decision=?`, output, decision)
	return err
}

func designRevisions(tx *sql.Tx) ([]DesignRevision, error) {
	rows, err := tx.Query(`SELECT review,output,decision,prior,started,coalesce(replacement,'') FROM design_returns ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []DesignRevision
	for rows.Next() {
		var item DesignRevision
		var data string
		if err = rows.Scan(&item.Review, &item.Output, &item.Decision, &data, &item.Started, &item.Replacement); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &item.Prior); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
