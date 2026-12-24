package work

import (
	"database/sql"
	"errors"
	"fmt"

	"gui2/internal/project"
)

// Planner is the job of the planner that a project always has. It also has the
// tickets without a design. A planner of one design only has the job
// planner-REF, where REF is that of the designer's job.
const Planner = "planner"

const plannerSchema = `
CREATE TABLE IF NOT EXISTS planner_assignments (
 job TEXT PRIMARY KEY NOT NULL, release TEXT NOT NULL REFERENCES planning_reviews(ref), started TEXT NOT NULL,
 planner TEXT NOT NULL DEFAULT 'planner'
);
-- Who plans a design, for each version that was given to a planner. The source is the same in all versions.
CREATE TEMP VIEW IF NOT EXISTS design_planners AS SELECT r.source,r.output,a.planner
 FROM planner_assignments a JOIN planning_reviews r ON r.ref=a.release;
-- Who plans a ticket that has a design: the design it was started from, also for a correction, or else the
-- plan that has it. One that only links it does not count. Ask plannerOf, which knows the others too.
CREATE TEMP VIEW IF NOT EXISTS ticket_planners AS SELECT t.ticket,d.planner FROM tickets t JOIN design_planners d ON d.output=t.revision
 UNION ALL SELECT t.ticket,a.planner FROM plan_tickets t JOIN effective_plans p USING(revision) JOIN planner_assignments a USING(job)
 WHERE t.ticket NOT IN (SELECT ticket FROM tickets);
-- Who wrote an order that has Plans: the planner of the plan that had the ticket then, also if none has it now.
CREATE TEMP VIEW IF NOT EXISTS order_planners AS SELECT d.revision,d.ticket,a.planner FROM ticket_details d JOIN detail_waits w USING(revision)
 JOIN json_each(w.plans) j JOIN plan_tickets t ON t.revision=j.value AND t.ticket=d.ticket JOIN plans p ON p.revision=t.revision JOIN planner_assignments a USING(job);
-- The planner still owes these a plan. A version that was returned, or whose assignment has another text by now,
-- is not owed. One on hold is.
CREATE TEMP VIEW IF NOT EXISTS open_planning AS SELECT a.*,(SELECT count(*) FROM planner_assignments n WHERE n.planner=a.planner)=1 AS first
 FROM planner_assignments a JOIN planning_reviews r ON r.ref=a.release JOIN design_reviews d ON d.ref=r.source
 JOIN design_assignments b USING(revision,assignment) WHERE NOT EXISTS(SELECT 1 FROM plans p WHERE p.job=a.job)
 AND 'return'<>(SELECT decision FROM planning_reviews WHERE output=r.output ORDER BY rowid DESC LIMIT 1)
 AND EXISTS(SELECT 1 FROM ` + currentOffer + ` JOIN design_assignments c USING(revision) WHERE c.assignment=b.assignment AND c.basis=b.basis);
-- This planner said that it can prepare no more. Demands says how long this holds.
CREATE TABLE IF NOT EXISTS exhausted (reason TEXT NOT NULL, supply TEXT NOT NULL, recorded TEXT NOT NULL, awaited TEXT,
 planner TEXT NOT NULL DEFAULT 'planner');`

// plannerOf is the job of whoever plans the ticket that this SQL expression names.
func plannerOf(ticket string) string {
	return `coalesce((SELECT planner FROM ticket_planners WHERE ticket=` + ticket + `),'` + Planner + `')`
}

func ticketPlanner(q queryer, ticket string) (job string, err error) {
	err = q.QueryRow(`SELECT `+plannerOf("?1"), ticket).Scan(&job)
	return job, err
}

// designPlanner is the job of whoever plans the design of this planning
// release, or was given an earlier version of it. It is empty if nobody was.
func designPlanner(q queryer, release string) (job string, err error) {
	err = q.QueryRow(`SELECT coalesce((SELECT planner FROM design_planners JOIN planning_reviews r USING(source) WHERE r.ref=? LIMIT 1),'')`, release).Scan(&job)
	return job, err
}

// planner is the job of this conversation, which has to be a planner's.
func planner(q queryer, actor project.Session) (job string, err error) {
	err = q.QueryRow(`SELECT job FROM initial_launches WHERE home=? AND session=? AND (job=? OR job IN (SELECT planner FROM planner_assignments))`, actor.Home, actor.ID, Planner).Scan(&job)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrAuthority
	}
	return job, err
}

type PlanningRequest struct{ Job, Output, Release string }

type PlannerInput struct {
	PlanningRequest
	Source       DesignInput
	Functional   FunctionalDesign
	PreviousPlan string `json:",omitempty"`
}

type PlannerAssignment struct {
	PlanningRequest
	Planner           string // its job
	Started           string
	NeedsImpactReview bool
	Superseded        bool         `json:",omitempty"`
	Plan              *PlanReceipt `json:",omitempty"`
}

// The release is permission to plan the specific handoff, not authority to
// implement it. Never send the manager's private comparison to the planner.
func (s *Store) PlannerInput(request PlanningRequest) (PlannerInput, error) {
	r, err := planningRelease(s.db, request)
	if err != nil {
		return PlannerInput{}, err
	}
	start, err := planningSource(s.db, r)
	if err != nil {
		return PlannerInput{}, err
	}
	input, err := s.planningMaterial(r, start)
	if err == nil {
		err = s.db.QueryRow(`SELECT revision FROM current_plans WHERE job=?`, request.Job).Scan(&input.PreviousPlan)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return input, err
}

func planningRelease(q queryer, request PlanningRequest) (DesignReview, error) {
	r, err := latestPlanning(q, request.Output)
	if err != nil {
		return DesignReview{}, err
	}
	if r == nil || r.Decision != "release" || r.Assignment != request.Job {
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

// TakeFirstPlanning reserves the planner with this job and its first assignment
// together. Only NotStarted resets this choice.
func (s *Store) TakeFirstPlanning(planner string, request PlanningRequest, evidence string) (Reservation, error) {
	return s.reserveLaunch(planner, evidence, func(tx *sql.Tx) error {
		return s.assignPlanning(tx, planner, request)
	})
}

// AssignPlanning gives a released design to a planner that is already there and
// keeps its session. Each has one design at a time.
func (s *Store) AssignPlanning(planner string, request PlanningRequest) error {
	return s.change(func(tx *sql.Tx) error {
		var paused, free bool
		if err := tx.QueryRow(`SELECT paused,EXISTS(SELECT 1 FROM initial_launches WHERE job=?1 AND not_started IS NULL) AND NOT EXISTS(SELECT 1 FROM open_planning WHERE planner=?1) FROM project_control`, planner).Scan(&paused, &free); err != nil {
			return err
		}
		if paused {
			return ErrPaused
		}
		if !free {
			return ErrReserved
		}
		return s.assignPlanning(tx, planner, request)
	})
}

func (s *Store) assignPlanning(tx *sql.Tx, planner string, request PlanningRequest) error {
	e, err := entry(tx, s.project.Manager)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrAuthority
	}
	if err = checkCurrentPlanning(tx, request); err != nil {
		return err
	}
	var assigned bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM planner_assignments WHERE job=?)`, request.Job).Scan(&assigned); err != nil {
		return err
	}
	if assigned {
		return ErrReserved
	}
	had, err := designPlanner(tx, request.Release)
	if err != nil {
		return err
	}
	if had != "" && had != planner {
		return fmt.Errorf("%w: this design is planned by %s", ErrAuthority, had)
	}
	_, err = tx.Exec(`INSERT INTO planner_assignments(job,release,started,planner) VALUES(?,?,?,?)`, request.Job, request.Release, now(), planner)
	return err
}

// planningDue lists the released designs that no planner has been given yet,
// oldest release first, each as the first start of its planner. A new version
// stays with the planner of the design, who may be there already.
func planningDue(tx *sql.Tx) (due []FirstStart, err error) {
	released, err := planningRequests(tx, `SELECT job,output,ref FROM planning_reviews r WHERE decision='release'
 AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=r.output AND n.rowid>r.rowid)
 AND NOT EXISTS(SELECT 1 FROM planner_assignments a WHERE a.job=r.job) ORDER BY r.rowid`)
	if err != nil {
		return nil, err
	}
	var taken bool // the job that every project has
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND not_started IS NULL)`, Planner).Scan(&taken); err != nil {
		return nil, err
	}
	for _, r := range released {
		job, err := designPlanner(tx, r.Release)
		if err == nil && job == "" {
			if job = Planner; taken { // This expression alone says who plans a new design.
				err = tx.QueryRow(`SELECT 'planner-'||source FROM planning_reviews WHERE ref=?`, r.Release).Scan(&job)
			}
			taken = true
		}
		if err != nil {
			return nil, err
		}
		due = append(due, FirstStart{Job: job, Kind: Planning, Planning: r})
	}
	return due, nil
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
func plannerAssignments(tx *sql.Tx, current ArchitectureView) ([]PlannerAssignment, error) {
	rows, err := tx.Query(`SELECT p.job,r.output,p.release,p.planner,p.started,r.source,d.assignment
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
		if err = rows.Scan(&a.Job, &a.Output, &a.Release, &a.Planner, &a.Started, &source, &id); err != nil {
			return nil, err
		}
		_, err = planningRelease(tx, a.PlanningRequest)
		if err != nil && !errors.Is(err, ErrStale) {
			return nil, err
		}
		a.NeedsImpactReview = err != nil || current.designers[id] != source
		var r PlanReceipt
		err = tx.QueryRow(`SELECT job,revision,previous,recorded,NOT EXISTS(SELECT 1 FROM effective_plans e WHERE e.revision=p.revision) FROM current_plans p WHERE job=?`, a.Job).Scan(&r.Job, &r.Revision, &r.Previous, &r.Recorded, &a.Superseded)
		if err == nil {
			a.Plan = &r
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
