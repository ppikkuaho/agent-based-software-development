package work

import (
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

// A returned design is an assignment to its original designer. Pass the
// manager's actual comparison, not a reconstruction of its reason.
type DesignReturnCall struct {
	TurnTarget
	Return     DesignReturn
	Comparison Comparison
}

func (s *Store) DesignReturnTarget(decision string) (DesignReturnCall, error) {
	var c DesignReturnCall
	ref := DesignReturn{Decision: decision}
	err := s.db.QueryRow(`SELECT source,output FROM planning_reviews WHERE ref=? AND decision='return'`, decision).Scan(&ref.Review, &ref.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrStale
	}
	if err != nil {
		return c, err
	}
	c.Return = ref
	c.TurnTarget, err = turnTarget(s.db, DesignJob(ref.Review), decision)
	if err != nil {
		return c, err
	}
	raw, err := s.project.Revision(decision)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal([]byte(raw), &c.Comparison)
	return c, err
}

func (s *Store) StartDesignReturn(c DesignReturnCall, evidence string) (Reservation, error) {
	if c.Job != DesignJob(c.Return.Review) || c.Request != c.Return.Decision {
		return Reservation{}, ErrStale
	}
	err := s.claimDesignReturn(c.Session, c.Return, func(tx *sql.Tx) error { return c.reserve(tx, evidence) })
	if err != nil {
		return Reservation{}, err
	}
	r := c.reservation(evidence)
	r.returned = &c.Return
	return r, nil
}

// A synchronous exec failure never transferred the assignment. Restore the
// previous held handoff, retaining the non-start in role_turns.
func undoDesignReturn(tx *sql.Tx, ref DesignReturn) error {
	res, err := tx.Exec(`UPDATE design_starts SET finished=(SELECT prior FROM design_returns WHERE decision=?)
 WHERE review=? AND finished IS NULL AND EXISTS (SELECT 1 FROM design_returns WHERE decision=? AND review=? AND output=? AND replacement IS NULL)`, ref.Decision, ref.Review, ref.Decision, ref.Review, ref.Output)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrAttempt
	}
	_, err = tx.Exec(`DELETE FROM design_returns WHERE decision=?`, ref.Decision)
	return err
}

// TakeDesignReturn is for the original session. It neither launches nor
// wakes one. Preserve the earlier receipt before charging the slot again.
func (s *Store) TakeDesignReturn(actor project.Session, ref DesignReturn) error {
	return s.claimDesignReturn(actor, ref, nil)
}

func (s *Store) claimDesignReturn(actor project.Session, ref DesignReturn, reserve func(*sql.Tx) error) error {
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
			if reserve != nil {
				return ErrReserved
			}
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
		if reserve != nil {
			if err = reserve(tx); err != nil {
				return err
			}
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

// A linked response is held for the manager to judge. A change to the
// wording is neither required nor proof that a finding was resolved.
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
