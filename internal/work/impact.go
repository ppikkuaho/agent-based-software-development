package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"gui2/internal/project"
)

// ImpactReview confirms that the identified orders remain applicable after
// a hold and recheck of the same functional output. It does not amend them.
type ImpactReview struct {
	Plan, Previous, Evidence string
	Orders                   map[string]string // ticket -> immutable detail revision
}

const impactSchema = `
CREATE TABLE IF NOT EXISTS claim_reviews (
 ref TEXT PRIMARY KEY NOT NULL, plan TEXT NOT NULL REFERENCES plans(revision),
 previous TEXT NOT NULL REFERENCES planning_reviews(ref),
 review TEXT NOT NULL REFERENCES planning_reviews(ref), recorded TEXT NOT NULL, stages TEXT NOT NULL,
 UNIQUE(previous,review)
);`

// ConfirmImpact is a manager decision, not a side effect of recording a plan.
// A prior receipt can be read again but never reinstates obsolete authority.
func (s *Store) ConfirmImpact(actor project.Session, decision ImpactReview) (string, error) {
	if actor != s.project.Manager {
		return "", ErrAuthority
	}
	if len(decision.Orders) == 0 || strings.TrimSpace(decision.Evidence) == "" || !completeRefs(decision.Plan, decision.Previous) {
		return "", ErrChanged
	}
	data, err := json.Marshal(decision)
	if err != nil {
		return "", err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return "", err
	}
	var exists bool
	if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM claim_reviews WHERE ref=?)`, ref).Scan(&exists); err != nil || exists {
		return ref, err
	}
	raw, err := s.project.Revision(decision.Plan)
	if err != nil {
		return "", err
	}
	var plan ImplementationPlan
	if err = json.Unmarshal([]byte(raw), &plan); err != nil {
		return "", err
	}
	if plan.Previous == "" || plan.Release == decision.Previous {
		return "", ErrStale
	}
	if _, err = s.PlannerInput(plan.PlanningRequest); err != nil {
		return "", err
	}
	if _, err = s.project.Revision(decision.Previous); err != nil {
		return "", err
	}
	for _, detail := range decision.Orders {
		if _, err = s.project.Revision(detail); err != nil {
			return "", err
		}
	}
	err = s.change(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM claim_reviews WHERE ref=?)`, ref).Scan(&exists); err != nil || exists {
			return err
		}
		if _, err := productionRoom(tx); err != nil {
			return err
		}
		if err := checkCurrentPlanning(tx, plan.PlanningRequest); err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM effective_plans WHERE job=? AND revision=?)`, plan.Job, decision.Plan).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrStale
		}
		// preserveClaims rejects any change to a started ticket's implementation
		// basis and coverage when the planner records a revision. Verify the
		// manager saw every affected claim, including intervening starts.
		rows, err := tx.Query(`SELECT c.ticket,n.detail,a.stage IS NOT NULL FROM normal_coverage c
    JOIN normal_claims n USING(ticket) JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision
    LEFT JOIN acceptances a ON a.stage=r.stage AND a.revision=r.revision
    WHERE c.revision=? AND r.review=?`, plan.Output, decision.Previous)
		if err != nil {
			return err
		}
		defer rows.Close()
		affected := map[string]string{}
		for rows.Next() {
			var ticket, detail string
			var accepted bool
			if err = rows.Scan(&ticket, &detail, &accepted); err != nil {
				return err
			}
			if accepted {
				return errors.New("cannot renew an acceptance through an order review")
			}
			affected[ticket] = detail
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if !maps.Equal(affected, decision.Orders) {
			return ErrStale
		}
		if _, err = tx.Exec(`INSERT INTO claim_reviews(ref,plan,previous,review,recorded,stages)
   SELECT ?,?,?,?,?,json_group_array(DISTINCT c.stage) FROM normal_coverage c
   JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision
   WHERE c.revision=? AND r.review=?`, ref, decision.Plan, decision.Previous, plan.Release, now(), plan.Output, decision.Previous); err != nil {
			return err
		}
		// Advance only the effective references. Keep normal_claims.inputs,
		// the retained order, all attempts and the decision chain unchanged.
		_, err = tx.Exec(`UPDATE releases SET review=? WHERE revision=? AND review=? AND stage IN
    (SELECT release_key FROM normal_coverage WHERE revision=?)`, plan.Release, plan.Output, decision.Previous, plan.Output)
		return err
	})
	if err != nil {
		return "", err
	}
	return ref, nil
}
