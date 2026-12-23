package work

import (
	"database/sql"
	"encoding/json"
	"errors"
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

// ReturnDesign gives a returned output back to its designer, which counts as
// the one design under way again. The earlier receipt moves into history.
func (s *Store) ReturnDesign(decision string) error {
	ref := DesignReturn{Decision: decision}
	err := s.db.QueryRow(`SELECT source,output FROM planning_reviews WHERE ref=? AND decision='return'`, decision).Scan(&ref.Review, &ref.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrStale
	}
	if err != nil {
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
		latest, err := latestPlanning(tx, ref.Output)
		if err != nil {
			return err
		}
		if latest == nil || latest.Ref != decision {
			return ErrStale
		}
		source, err := planningSource(tx, *latest)
		if err != nil {
			return err // Claimed before, or replaced.
		}
		if err = checkDesignRelease(tx, source); err != nil {
			return err
		}
		if active, err := activeDesign(tx); err != nil {
			return err
		} else if active != nil {
			return ErrDesignerBusy
		}
		if _, err = tx.Exec(`INSERT INTO design_returns(decision,review,output,prior,started)
   SELECT ?,review,?,finished,? FROM design_starts WHERE review=? AND finished IS NOT NULL`, decision, ref.Output, now(), ref.Review); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE design_starts SET finished=NULL WHERE review=?`, ref.Review)
		return err
	})
}

// lastReturn is what a designer answers with its next offer, or answered with
// the last one if that offer is repeated.
func lastReturn(q queryer, review string) (*DesignReturn, error) {
	r := DesignReturn{Review: review}
	err := q.QueryRow(`SELECT output,decision FROM design_returns WHERE review=? ORDER BY rowid DESC LIMIT 1`, review).Scan(&r.Output, &r.Decision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

// A linked response is held for the manager to judge. A change to the
// wording is neither required nor proof that a finding was resolved.
func finishReturn(tx *sql.Tx, d FunctionalDesign, output string) error {
	if d.Return == nil {
		return nil
	}
	res, err := tx.Exec(`UPDATE design_returns SET replacement=? WHERE decision=? AND review=? AND output=? AND replacement IS NULL`, output, d.Return.Decision, d.Review, d.Return.Output)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrStale
	}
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
