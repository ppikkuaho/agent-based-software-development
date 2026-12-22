package work

import (
	"database/sql"
	"errors"
)

// The process key is project-local, not the identity of a planning job. A
// second released design must not create another persistent planner.
const Planner = "planner"

const plannerSchema = `
CREATE TABLE IF NOT EXISTS planner_assignments (
 job TEXT PRIMARY KEY NOT NULL, release TEXT NOT NULL REFERENCES planning_reviews(ref),
 evidence TEXT UNIQUE NOT NULL, started TEXT NOT NULL
);`

type PlanningRequest struct{ Job, Output, Release string }

type PlannerInput struct {
	PlanningRequest
	Source     DesignInput
	Functional FunctionalDesign
}

type PlannerAssignment struct {
	PlanningRequest
	Evidence, Started string
	NeedsImpactReview bool
	Superseded        bool         `json:",omitempty"`
	RecallPending     bool         `json:",omitempty"`
	Plan              *PlanReceipt `json:",omitempty"`
}

// The release is permission to plan the specific handoff, not authority to
// implement it. Never send the manager's private comparison to the planner.
func (s *Store) PlannerInput(request PlanningRequest) (PlannerInput, error) {
	input, _, err := s.preparePlanning(request)
	return input, err
}

func planningRelease(q queryer, request PlanningRequest) (DesignReview, error) {
	r, err := latestPlanning(q, request.Output)
	if err != nil {
		return DesignReview{}, err
	}
	if r == nil || r.Decision != "release" || r.Ref != request.Release || r.Assignment != request.Job {
		return DesignReview{}, ErrStale
	}
	return *r, nil
}

func (s *Store) preparePlanning(request PlanningRequest) (PlannerInput, DesignStart, error) {
	var input PlannerInput
	r, err := planningRelease(s.db, request)
	if err != nil {
		return input, DesignStart{}, err
	}
	start, err := planningSource(s.db, r)
	if err != nil {
		return input, DesignStart{}, err
	}
	if _, err = s.project.Revision(r.Ref); err != nil {
		return input, DesignStart{}, err
	}
	input, err = s.planningMaterial(r, start)
	return input, start, err
}

// TakeFirstPlanning reserves the single planner and the first assignment
// together. Only a definite non-start may reset this choice.
func (s *Store) TakeFirstPlanning(request PlanningRequest, evidence string) (Reservation, error) {
	_, start, err := s.preparePlanning(request)
	if err != nil {
		return Reservation{}, err
	}
	return s.reserveLaunch(Planner, evidence, func(tx *sql.Tx) error {
		return s.assignPlanning(tx, request, start, evidence)
	})
}

func (s *Store) assignPlanning(tx *sql.Tx, request PlanningRequest, start DesignStart, evidence string) error {
	e, err := entry(tx, s.project.Manager)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrAuthority
	}
	r, err := planningRelease(tx, request)
	if err != nil {
		return err
	}
	if err = checkPlanningSource(tx, r, start); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO planner_assignments(job,release,evidence,started) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, request.Job, request.Release, evidence, now())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrReserved
	}
	return err
}

// Inspect from the assignment side too: a return can move the original
// output into history. Its started work must still be visible for review.
func plannerAssignments(tx *sql.Tx, current ArchitectureView, plans, recalls, effective bool) ([]PlannerAssignment, error) {
	rows, err := tx.Query(`SELECT p.job,r.output,p.release,p.evidence,p.started,r.source,d.assignment
 FROM planner_assignments p JOIN planning_reviews r ON r.ref=p.release
 JOIN design_reviews d ON d.ref=r.source ORDER BY p.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PlannerAssignment
	for rows.Next() {
		var a PlannerAssignment
		var source, id string
		if err = rows.Scan(&a.Job, &a.Output, &a.Release, &a.Evidence, &a.Started, &source, &id); err != nil {
			return nil, err
		}
		_, err = planningRelease(tx, a.PlanningRequest)
		if err != nil && !errors.Is(err, ErrStale) {
			return nil, err
		}
		a.NeedsImpactReview = err != nil || current.Reviews[id].Ref != source
		if recalls {
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_recalls WHERE evidence=? AND confirmed IS NULL AND not_started IS NULL)`, a.Evidence).Scan(&a.RecallPending); err != nil {
				return nil, err
			}
		}
		if plans {
			var r PlanReceipt
			err = tx.QueryRow(`SELECT job,revision,previous,recorded FROM current_plans WHERE job=?`, a.Job).Scan(&r.Job, &r.Revision, &r.Previous, &r.Recorded)
			if err == nil {
				a.Plan = &r
				if effective {
					if err = tx.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM effective_plans WHERE revision=?)`, r.Revision).Scan(&a.Superseded); err != nil {
						return nil, err
					}
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
