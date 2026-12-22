package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gui2/internal/project"
)

// Tickets, attempts, capacity charges, submissions and landings have one
// home. The normal claim adds the exact planner inputs for later rechecks.
const normalSchema = impactSchema + `
CREATE TABLE IF NOT EXISTS normal_claims (
 ticket TEXT PRIMARY KEY NOT NULL REFERENCES tickets(ticket),
 detail TEXT NOT NULL REFERENCES ticket_details(revision), inputs TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS normal_coverage (
 ticket TEXT NOT NULL REFERENCES normal_claims(ticket),
 stage TEXT NOT NULL, revision TEXT NOT NULL, release_key TEXT NOT NULL,
 PRIMARY KEY(ticket,stage,revision), FOREIGN KEY(release_key,revision) REFERENCES releases(stage,revision)
);`

type orderInputs struct {
	Planner  project.Session
	Plans    []string
	Requests []PlanningRequest
}

type normalOrder struct {
	Order
	detail string
	inputs orderInputs
}

// ProductionOrder resolves a planned ticket or a linked correction, never
// a prepared order. Take checks the revision again when claiming the work.
func (s *Store) ProductionOrder(ticket string) (string, error) {
	var revision string
	err := s.db.QueryRow(`SELECT coalesce(
 (SELECT revision FROM ticket_details WHERE ticket=?1 ORDER BY rowid DESC LIMIT 1),
 (SELECT revision FROM fix_authority WHERE ticket=?1), '')`, ticket).Scan(&revision)
	if err == nil && revision == "" {
		return "", ErrAuthority
	}
	return revision, err
}

// Read and verify retained files before taking the write lock. Rebuild
// from the request rather than trusting a previously materialized order.
func (s *Store) normalOrder(ticket, revision string) (*normalOrder, error) {
	var latest, request string
	err := s.db.QueryRow(`SELECT revision,request FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1`, ticket).Scan(&latest, &request)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if latest != revision {
		return nil, ErrStale
	}
	var planner project.Session
	if err = s.db.QueryRow(`SELECT home,session FROM initial_launches WHERE job=? AND session IS NOT NULL`, Planner).Scan(&planner.Home, &planner.ID); err != nil {
		return nil, err
	}
	raw, err := s.project.Revision(request)
	if err != nil {
		return nil, err
	}
	var d TicketDetail
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, err
	}
	if d.Ticket != ticket {
		return nil, ErrChanged
	}
	order, inputs, err := s.buildOrder(d)
	if err != nil {
		return nil, err
	}
	stored, err := s.project.Revision(latest)
	if err != nil {
		return nil, err
	}
	data, err := marshalOrder(order, d.Previous)
	if err != nil {
		return nil, err
	}
	if string(data) != stored {
		return nil, ErrChanged
	}
	if err = s.ensurePlanWaits(); err != nil {
		return nil, err
	}
	return &normalOrder{order, latest, orderInputs{planner, d.Plans, inputs}}, nil
}

func (in orderInputs) current(tx *sql.Tx, ticket, detail string) error {
	var latest string
	if err := tx.QueryRow(`SELECT revision FROM ticket_details WHERE ticket=? ORDER BY rowid DESC LIMIT 1`, ticket).Scan(&latest); err != nil {
		return err
	}
	if detail != latest {
		return ErrStale
	}
	// Only the membership comparison follows narrative revisions. Keep
	// the original plan references on the immutable order and claim.
	refs := make([]string, len(in.Plans))
	for i, pinned := range in.Plans {
		if err := tx.QueryRow(`SELECT current FROM order_plans WHERE pinned=?`, pinned).Scan(&refs[i]); errors.Is(err, sql.ErrNoRows) {
			return ErrStale
		} else if err != nil {
			return err
		}
	}
	slices.Sort(refs)
	return checkOrderInputs(tx, in.Planner, ticket, refs, in.Requests)
}

// A capability name may occur in multiple designs. Qualify its internal
// release key with the exact output. Public stage references remain pairs.
func stageKey(ref StageRef) string { return "design:" + ref.Revision + ":" + ref.Stage }

func (o *normalOrder) bind(tx *sql.Tx) error {
	if err := o.inputs.current(tx, o.Ticket, o.detail); err != nil {
		return err
	}
	if err := planDependencies(tx); err != nil {
		return err
	}
	var owned bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=?)`, o.Ticket).Scan(&owned); err != nil {
		return err
	}
	if owned {
		return ErrOwned
	}
	for _, stage := range o.Planned.Coverage {
		key := stageKey(stage.StageRef)
		i := slices.Index(o.inputs.Plans, stage.Plan)
		if i < 0 {
			return ErrStale
		}
		review := o.inputs.Requests[i].Release
		var collision, exists bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM releases WHERE (stage=? AND revision=?) OR (stage=? AND (revision<>? OR review<>?)))
   OR EXISTS(SELECT 1 FROM releases WHERE stage=? AND NOT EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=?)),
   EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=?)`, stage.Stage, stage.Revision, key, stage.Revision, review, key, key, key).Scan(&collision, &exists)
		if err != nil {
			return err
		}
		if collision {
			return ErrChanged
		}
		if !exists {
			if _, err = tx.Exec(`INSERT INTO releases(stage,revision,review,previous) VALUES(?,?,?,'')`, key, stage.Revision, review); err != nil {
				return err
			}
		}
		accepted, err := acceptance(tx, StageRef{key, stage.Revision})
		if err != nil {
			return err
		}
		if accepted != nil {
			return ErrStale
		}
	}
	data, err := json.Marshal(o.Order)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO tickets(ticket,stage,revision,details) VALUES(?,?,?,?)`, o.Ticket, stageKey(StageRef{o.Stage, o.Revision}), o.Revision, string(data)); err != nil {
		return err
	}
	sources, err := json.Marshal(o.inputs)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO normal_claims(ticket,detail,inputs) VALUES(?,?,?)`, o.Ticket, o.detail, string(sources)); err != nil {
		return err
	}
	for _, stage := range o.Planned.Coverage {
		if _, err = tx.Exec(`INSERT INTO normal_coverage(ticket,stage,revision,release_key) VALUES(?,?,?,?)`, o.Ticket, stage.Stage, stage.Revision, stageKey(stage.StageRef)); err != nil {
			return err
		}
	}
	return nil
}

func activeTicket(tx *sql.Tx, ticket string) (int, error) {
	var raw string
	err := tx.QueryRow(`SELECT inputs FROM normal_claims WHERE ticket=?`, ticket).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		// A coordinator-issued fix is scoped to the original published stage,
		// not a planner claim or a grant for the prepared trial.
		var decision, output, review string
		err = tx.QueryRow(`SELECT decision,revision,review FROM fix_authority WHERE ticket=?`, ticket).Scan(&decision, &output, &review)
		if errors.Is(err, sql.ErrNoRows) {
			return active(tx)
		}
		if err != nil {
			return 0, err
		}
		if err = currentFix(tx, decision); err != nil {
			return 0, err
		}
		if err = currentNormalReview(tx, output, review); err != nil {
			return 0, err
		}
		return productionRoom(tx)
	}
	if err != nil {
		return 0, err
	}
	slots, err := productionRoom(tx)
	if err != nil {
		return 0, err
	}
	var in orderInputs
	if err = json.Unmarshal([]byte(raw), &in); err != nil {
		return 0, err
	}
	// The claimed detail stays pinned. Only an explicit impact review can
	// advance the release for a covered output. Do not renew external waits.
	for i := range in.Plans {
		req := &in.Requests[i]
		if err = tx.QueryRow(`SELECT r.review FROM normal_coverage c JOIN releases r
   ON r.stage=c.release_key AND r.revision=c.revision JOIN planning_reviews p ON p.ref=r.review
   WHERE c.ticket=? AND c.revision=? ORDER BY p.rowid DESC LIMIT 1`, ticket, req.Output).Scan(&req.Release); err != nil {
			return 0, err
		}
	}
	return slots, checkOrderReleases(tx, in.Planner, len(in.Plans), in.Requests)
}

// A plan may continue to evolve around started work. Its ticket content
// and complete set of stage obligations cannot change under an implementer.
func preserveClaims(tx *sql.Tx) error {
	var ticket string
	err := tx.QueryRow(`WITH coverage AS (
  SELECT w.ticket,w.stage,w.output FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
  JOIN normal_claims n ON n.ticket=w.ticket
 ), lost AS (
  SELECT ticket,stage,revision FROM normal_coverage EXCEPT SELECT * FROM coverage
 ), added AS (
  SELECT * FROM coverage EXCEPT SELECT ticket,stage,revision FROM normal_coverage
 )
 SELECT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 JOIN normal_coverage c ON c.stage=w.stage AND c.revision=w.output
 JOIN acceptances a ON a.stage=c.release_key AND a.revision=c.revision
 WHERE NOT EXISTS(SELECT 1 FROM normal_coverage prior WHERE prior.ticket=w.ticket AND prior.stage=w.stage AND prior.revision=w.output)
 UNION ALL SELECT ticket FROM lost UNION ALL SELECT ticket FROM added UNION ALL
 SELECT n.ticket FROM normal_claims n JOIN json_each(n.inputs,'$.Plans') source
 JOIN ticket_versions pinned ON pinned.ticket=n.ticket AND pinned.revision=source.value
 WHERE NOT EXISTS(SELECT 1 FROM ticket_versions v JOIN effective_plans p USING(revision)
 WHERE v.ticket=n.ticket AND v.basis=pinned.basis)`).Scan(&ticket)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: review impact on started ticket %s", ErrOwned, ticket)
}
