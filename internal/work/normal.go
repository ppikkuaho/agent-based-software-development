package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	// Only the membership comparison follows later plans. Keep the original
	// plan references on the immutable order and claim.
	refs := make([]string, len(in.Plans))
	for i, pinned := range in.Plans {
		if err := tx.QueryRow(`SELECT current FROM order_plans WHERE pinned=? AND ticket=?`, pinned, ticket).Scan(&refs[i]); errors.Is(err, sql.ErrNoRows) {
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
		var collision, live bool
		var recorded sql.NullString
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM releases WHERE (stage=?1 AND revision=?2) OR (stage=?3 AND revision<>?2))
   OR EXISTS(SELECT 1 FROM releases WHERE stage=?3 AND NOT EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=?3)),
   (SELECT review FROM releases WHERE stage=?3),
   EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=?3 AND ticket NOT IN (SELECT ticket FROM withdrawn))`, stage.Stage, stage.Revision, key).Scan(&collision, &recorded, &live)
		if err != nil {
			return err
		}
		if collision {
			return ErrChanged
		}
		switch {
		case !recorded.Valid:
			_, err = tx.Exec(`INSERT INTO releases(stage,revision,review,previous) VALUES(?,?,?,'')`, key, stage.Revision, review)
		case recorded.String == review:
		case live:
			err = unmet{Confirm, stage.Stage, "work on stage " + stage.Stage + " rests on an earlier release until the manager confirms it"}
		default: // Everything on the earlier release was withdrawn.
			_, err = tx.Exec(`UPDATE releases SET review=? WHERE stage=?`, review, key)
		}
		if err != nil {
			return err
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

// activeTicket says whether work on a started ticket may go on, and returns the
// slots of the grant it uses.
func activeTicket(tx *sql.Tx, ticket string) (int, error) {
	inputs, err := claimInputs(tx, ticket)
	if err != nil {
		return 0, err
	}
	if inputs == nil {
		return active(tx) // the separate grant for the prepared trial
	}
	slots, err := productionRoom(tx)
	if err != nil {
		return 0, err
	}
	if gone, err := isWithdrawn(tx, ticket); err != nil {
		return 0, err
	} else if gone {
		return 0, fmt.Errorf("%w: ticket %s was withdrawn", ErrAttempt, ticket)
	}
	var decision string
	if err = tx.QueryRow(`SELECT coalesce((SELECT decision FROM fix_authority WHERE ticket=?),'')`, ticket).Scan(&decision); err != nil {
		return 0, err
	}
	if decision != "" {
		if err = currentFix(tx, decision); err != nil {
			return 0, err
		}
	}
	a, err := change(tx, ticket, inputs)
	if err == nil && a != nil {
		err = fmt.Errorf("%w: %s; the manager decides about ticket %s", ErrStale, a.Change, ticket)
	}
	return slots, err
}

// A plan may continue to evolve around started work. Its ticket content and
// complete set of stage obligations cannot change under an implementer. The
// plan may only drop a ticket that is finished, was withdrawn or goes on as
// ordered by the manager's decision. Work that was ordered for something else
// never fills a new stage, so its name cannot be planned again.
func preserveClaims(tx *sql.Tx, p ImplementationPlan) error {
	names := map[string]bool{}
	for _, t := range p.Tickets {
		names[t.Ticket] = true
	}
	for _, link := range p.Shared {
		names[link.Ticket] = true
	}
	for ticket := range names {
		if gone, err := isWithdrawn(tx, ticket); err != nil {
			return err
		} else if gone {
			return fmt.Errorf("ticket %s was withdrawn; plan what is still needed under a new name", ticket)
		}
	}
	const planned = `WITH coverage AS (
  SELECT w.ticket,w.stage,w.output FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
  JOIN normal_claims n ON n.ticket=w.ticket
 ) `
	added, err := strs(tx, planned+`SELECT DISTINCT ticket FROM (SELECT * FROM coverage EXCEPT SELECT ticket,stage,revision FROM normal_coverage)`)
	if err != nil {
		return err
	}
	if len(added) != 0 {
		return fmt.Errorf("already ordered without this stage: %s; plan what is still needed under a new name", strings.Join(added, ", "))
	}
	const open = `completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn)`
	changed, err := strs(tx, planned+`, touched AS (
 SELECT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 JOIN normal_coverage c ON c.stage=w.stage AND c.revision=w.output
 JOIN acceptances a ON a.stage=c.release_key AND a.revision=c.revision
 WHERE NOT EXISTS(SELECT 1 FROM normal_coverage prior WHERE prior.ticket=w.ticket AND prior.stage=w.stage AND prior.revision=w.output)
 UNION ALL SELECT n.ticket FROM normal_claims n JOIN json_each(n.inputs,'$.Plans') source
 JOIN ticket_versions pinned ON pinned.ticket=n.ticket AND pinned.revision=source.value
 WHERE n.ticket IN (SELECT ticket FROM coverage) AND NOT EXISTS(SELECT 1 FROM ticket_versions v JOIN effective_plans p USING(revision)
 WHERE v.ticket=n.ticket AND v.basis=pinned.basis))
 SELECT DISTINCT ticket FROM touched LEFT JOIN tickets USING(ticket) WHERE `+open)
	if err != nil {
		return err
	}
	dropped, err := strs(tx, planned+`SELECT DISTINCT ticket FROM (SELECT ticket,stage,revision FROM normal_coverage EXCEPT SELECT * FROM coverage)
 JOIN tickets USING(ticket) WHERE `+open)
	if err != nil {
		return err
	}
	for _, ticket := range dropped {
		if ok, err := settled(tx, ticket); err != nil {
			return err
		} else if !ok {
			changed = append(changed, ticket)
		}
	}
	if len(changed) != 0 {
		return fmt.Errorf("%w: review impact on started ticket %s", ErrOwned, strings.Join(changed, ", "))
	}
	return nil
}
