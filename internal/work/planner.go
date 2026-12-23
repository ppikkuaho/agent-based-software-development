package work

import (
	"database/sql"
	"errors"
	"fmt"
)

// The process key is project-local, not the identity of a planning job. A
// second released design must not create another persistent planner.
const Planner = "planner"

const plannerSchema = `
CREATE TABLE IF NOT EXISTS planner_assignments (
 job TEXT PRIMARY KEY NOT NULL, release TEXT NOT NULL REFERENCES planning_reviews(ref), started TEXT NOT NULL
);
-- One job for each design. A later release of the same design asks for the
-- plan to be compared again, not for another job or a silent endorsement.
CREATE TABLE IF NOT EXISTS planner_rechecks (
 release TEXT PRIMARY KEY NOT NULL REFERENCES planning_reviews(ref), job TEXT NOT NULL REFERENCES planner_assignments(job),
 previous TEXT NOT NULL REFERENCES plans(revision), started TEXT NOT NULL
);
CREATE VIEW IF NOT EXISTS planner_turns AS
 SELECT a.job,coalesce(c.release,a.release) AS release,coalesce(c.started,a.started) AS started,c.previous
 FROM planner_assignments a LEFT JOIN planner_rechecks c ON c.rowid=(SELECT max(rowid) FROM planner_rechecks WHERE job=a.job);
-- The planner still owes these a plan, or a comparison of its earlier one.
CREATE VIEW IF NOT EXISTS open_planning AS
 SELECT t.*,(SELECT count(*) FROM planner_assignments)=1 AND t.previous IS NULL AS first FROM planner_turns t
 LEFT JOIN current_plans p USING(job) WHERE p.revision IS NULL OR p.revision=t.previous;
-- The planner said that it can prepare no more. This holds until a ticket is
-- finished or a plan changes.
CREATE TABLE IF NOT EXISTS exhausted (reason TEXT NOT NULL, supply TEXT NOT NULL, recorded TEXT NOT NULL);`

type PlanningRequest struct{ Job, Output, Release string }

type PlannerInput struct {
	PlanningRequest
	Source       DesignInput
	Functional   FunctionalDesign
	PreviousPlan string `json:",omitempty"`
}

type PlannerAssignment struct {
	PlanningRequest
	Started           string
	NeedsImpactReview bool
	Superseded        bool         `json:",omitempty"`
	RecheckPending    bool         `json:",omitempty"`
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

// A current planning decision is necessary but not sufficient: its
// functional source must still have the same released architecture basis.
func checkCurrentPlanning(tx *sql.Tx, request PlanningRequest) error {
	release, err := planningRelease(tx, request)
	if err != nil {
		return err
	}
	start, err := planningSource(tx, release)
	if err != nil {
		return err
	}
	return checkDesignRelease(tx, start)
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
	if err == nil {
		err = s.db.QueryRow(`SELECT revision FROM current_plans WHERE job=?`, request.Job).Scan(&input.PreviousPlan)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err == nil && input.PreviousPlan != "" {
			_, err = s.project.Revision(input.PreviousPlan)
		}
	}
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
		return s.assignPlanning(tx, request, start)
	})
}

// AssignPlanning gives the next released design to the planner that is already
// there and keeps its session. It has one design at a time.
func (s *Store) AssignPlanning(request PlanningRequest) error {
	_, start, err := s.preparePlanning(request)
	if err != nil {
		return err
	}
	return s.change(func(tx *sql.Tx) error {
		var paused, free bool
		if err := tx.QueryRow(`SELECT paused,EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND not_started IS NULL) AND NOT EXISTS(SELECT 1 FROM open_planning) FROM project_control`, Planner).Scan(&paused, &free); err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		if !free {
			return ErrReserved
		}
		// The new plan of a replaced design would be refused while a started
		// ticket of the old one waits for the manager.
		started, err := strs(tx, `SELECT DISTINCT c.ticket FROM normal_coverage c JOIN tickets USING(ticket) JOIN planning_reviews old ON old.output=c.revision
 JOIN planning_reviews new ON new.source=old.source WHERE new.ref=? AND c.revision<>new.output AND completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn)`, request.Release)
		if err != nil {
			return err
		}
		for _, ticket := range started {
			if ok, err := settled(tx, ticket); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("%w: started on the design that this one replaces: %s", ErrOwned, ticket)
			}
		}
		return s.assignPlanning(tx, request, start)
	})
}

func (s *Store) assignPlanning(tx *sql.Tx, request PlanningRequest, start DesignStart) error {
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
	var assigned bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_assignments WHERE job=?)`, request.Job).Scan(&assigned); err != nil {
		return err
	}
	if !assigned {
		_, err = tx.Exec(`INSERT INTO planner_assignments(job,release,started) VALUES(?,?,?)`, request.Job, request.Release, now())
		return err
	}
	res, err := tx.Exec(`INSERT INTO planner_rechecks(release,job,previous,started) SELECT ?1,job,p.revision,?2 FROM current_plans p
 WHERE job=?3 AND NOT EXISTS(SELECT 1 FROM planner_turns t WHERE t.job=p.job AND t.release=?1) ON CONFLICT DO NOTHING`, request.Release, now(), request.Job)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrReserved
	}
	return err
}

// planningDue lists the released designs the planner has not been given yet,
// oldest release first, once it owes nothing else.
func planningDue(tx *sql.Tx) ([]PlanningRequest, error) {
	return planningRequests(tx, `SELECT job,output,ref FROM planning_reviews r WHERE decision='release'
 AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=r.output AND n.rowid>r.rowid)
 AND NOT EXISTS(SELECT 1 FROM planner_turns t WHERE t.release=r.ref) AND NOT EXISTS(SELECT 1 FROM open_planning) ORDER BY r.rowid`)
}

// planningRequests keeps those whose design is still released for planning, on
// an architecture that still stands.
func planningRequests(tx *sql.Tx, query string) ([]PlanningRequest, error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found, current []PlanningRequest
	for rows.Next() {
		var r PlanningRequest
		if err = rows.Scan(&r.Job, &r.Output, &r.Release); err != nil {
			return nil, err
		}
		found = append(found, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, r := range found {
		if err = checkCurrentPlanning(tx, r); err == nil {
			current = append(current, r)
		} else if !errors.Is(err, ErrStale) {
			return nil, err
		}
	}
	return current, nil
}

// Inspect from the assignment side too: a return can move the original
// output into history. Its started work must still be visible for review.
func plannerAssignments(tx *sql.Tx, current ArchitectureView, tables map[string]bool) ([]PlannerAssignment, error) {
	rows, err := tx.Query(`SELECT p.job,r.output,p.release,p.started,r.source,d.assignment,coalesce(p.previous,'')
 FROM planner_turns p JOIN planner_assignments a USING(job) JOIN planning_reviews r ON r.ref=p.release
 JOIN design_reviews d ON d.ref=r.source ORDER BY a.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PlannerAssignment
	for rows.Next() {
		var a PlannerAssignment
		var source, id, previous string
		if err = rows.Scan(&a.Job, &a.Output, &a.Release, &a.Started, &source, &id, &previous); err != nil {
			return nil, err
		}
		_, err = planningRelease(tx, a.PlanningRequest)
		if err != nil && !errors.Is(err, ErrStale) {
			return nil, err
		}
		a.NeedsImpactReview = err != nil || current.Reviews[id].Ref != source
		if tables["plans"] {
			var r PlanReceipt
			err = tx.QueryRow(inspectPlans+`SELECT job,revision,previous,recorded,NOT EXISTS(SELECT 1 FROM effective_plans e WHERE e.revision=p.revision) FROM current_plans p WHERE job=?`, a.Job).Scan(&r.Job, &r.Revision, &r.Previous, &r.Recorded, &a.Superseded)
			if err == nil {
				a.Plan = &r
				a.RecheckPending = r.Revision == previous
				a.NeedsImpactReview = a.NeedsImpactReview || a.RecheckPending

			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
