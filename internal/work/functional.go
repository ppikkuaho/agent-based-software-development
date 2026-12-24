package work

import (
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// Requires names capability prerequisites, not ticket dependencies. These are
// proposals; no stage is released or accepted by a designer's submission.
type FunctionalStage struct {
	Stage, Criteria string
	Requires        []string `json:",omitempty"`
	Small           bool     `json:",omitempty"` // shares its QA with the other small ones of the design
}

type FunctionalDesign struct {
	Return                          *DesignReturn `json:",omitempty"`
	Review, Design, Trace, Planning string
	Stages                          []FunctionalStage
}

// The stored output is an immutable reference. The planning identity is
// derived from that output, not created by a second, interruptible action.
type DesignReceipt struct {
	Output, PlanningJob, Offered string
	Small                        []string `json:",omitempty"` // the names of the small stages
}

type PlanningHandoff struct {
	DesignStart
	ReviewedRevision string
	DesignReceipt
	NeedsImpactReview bool
	PlanningReview    *DesignReview `json:",omitempty"`
}

func (d FunctionalDesign) validate() error {
	if !completeRefs(d.Review, d.Design, d.Trace, d.Planning) || len(d.Stages) == 0 {
		return errors.New("design, trace, planning assignment and stages required")
	}
	seen := make(map[string]bool)
	for _, stage := range d.Stages {
		if !completeRefs(stage.Stage, stage.Criteria) || seen[stage.Stage] {
			return errors.New("unique stages with acceptance criteria required")
		}
		seen[stage.Stage] = true
		for _, dep := range stage.Requires {
			if !completeRefs(dep) || dep == stage.Stage {
				return errors.New("functional prerequisite must name another stage")
			}
		}
	}
	return nil
}

func designer(q queryer, actor project.Session, review string) (DesignReceipt, error) {
	var data sql.NullString
	err := q.QueryRow(`SELECT s.finished FROM design_starts s JOIN initial_launches l ON l.job=?
 WHERE s.review=? AND l.home=? AND l.session=?`, designJob(review), review, actor.Home, actor.ID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return DesignReceipt{}, ErrAuthority
	}
	if err != nil || !data.Valid {
		return DesignReceipt{}, err
	}
	var receipt DesignReceipt
	err = json.Unmarshal([]byte(data.String), &receipt)
	return receipt, err
}

// OfferFunctional preserves in-flight work during pause or supersession.
// Until the manager decides about a design, its designer can replace it.
// An old replay must not affect a newer designer or create another planning job.
func (s *Store) OfferFunctional(actor project.Session, d FunctionalDesign) (DesignReceipt, error) {
	if err := d.validate(); err != nil {
		return DesignReceipt{}, err
	}
	if _, err := designer(s.db, actor, d.Review); err != nil {
		return DesignReceipt{}, err
	}
	// Link the answer to what the manager returned.
	var err error
	if d.Return, err = lastReturn(s.db, d.Review); err != nil {
		return DesignReceipt{}, err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return DesignReceipt{}, err
	}
	output, err := s.project.Retain(string(data))
	if err != nil {
		return DesignReceipt{}, err
	}
	var receipt DesignReceipt
	err = s.change(func(tx *sql.Tx) error {
		prior, err := designer(tx, actor, d.Review)
		if err != nil {
			return err
		}
		if prior.Output == output {
			receipt = prior
			return nil
		}
		receipt, err = priorDesign(tx, d.Review, output)
		if err != nil || receipt.Output != "" {
			return err
		}
		if decided, err := latestPlanning(tx, prior.Output); err != nil {
			return err
		} else if decided != nil {
			return errors.New("The manager has decided about this design. A changed one can be handed in after a return.")
		}
		if err = finishReturn(tx, d, prior.Output, output); err != nil {
			return err
		}
		receipt = DesignReceipt{Output: output, PlanningJob: "planning-" + output, Offered: now()}
		for _, stage := range d.Stages {
			if stage.Small {
				receipt.Small = append(receipt.Small, stage.Stage)
			}
		}
		encoded, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE design_starts SET finished=? WHERE review=?`, string(encoded), d.Review)
		return err
	})
	if err != nil {
		return DesignReceipt{}, err
	}
	return receipt, nil
}

// planningHandoffs reports submitted assignments, never permission to
// start the planner. Compare the original review with today's applicable one
// even after the active designer is gone.
func planningHandoffs(tx *sql.Tx, current ArchitectureView) ([]PlanningHandoff, error) {
	rows, err := tx.Query(`SELECT s.revision,s.assignment,a.basis,s.review,s.started,r.revision,s.finished
 FROM design_starts s JOIN design_assignments a USING(revision,assignment)
 JOIN design_reviews r ON r.ref=s.review WHERE s.finished IS NOT NULL ORDER BY s.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PlanningHandoff
	for rows.Next() {
		var h PlanningHandoff
		var data string
		if err = rows.Scan(&h.Revision, &h.ID, &h.Basis, &h.Review, &h.Started, &h.ReviewedRevision, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &h.DesignReceipt); err != nil {
			return nil, err
		}
		h.NeedsImpactReview = current.designers[h.ID] != h.Review
		if h.PlanningReview, err = latestPlanning(tx, h.Output); err != nil {
			return nil, err
		}
		result = append(result, h)
	}
	return result, rows.Err()
}
