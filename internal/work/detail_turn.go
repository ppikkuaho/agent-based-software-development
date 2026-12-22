package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"gui2/internal/project"
)

// A supplied estimate, not a quota or a decision about when to replenish.
// The planner chooses which related tickets to detail on this checked plan.
type DetailNeed struct{ Key, Plan, Amount, Reason string }

type DetailTurn struct {
	DetailNeed
	Evidence, Reserved, Confirmed, Detail, Exhausted string
}

type DetailCall struct {
	need       DetailNeed
	request    PlanningRequest
	candidates []string
}

func (c DetailCall) Input() (DetailNeed, []string) { return c.need, slices.Clone(c.candidates) }

// An earlier detail of an obsolete plan is not supply for this plan.
func detailCandidates(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, plan string) ([]string, error) {
	rows, err := q.Query(`WITH prepared AS (`+currentDetails+`)
 SELECT DISTINCT t.ticket FROM plan_waits t JOIN effective_plans p ON p.revision=t.plan
 WHERE t.plan=? AND NOT EXISTS(SELECT 1 FROM normal_claims WHERE ticket=t.ticket)
 AND NOT EXISTS(SELECT 1 FROM prepared d WHERE d.ticket=t.ticket) ORDER BY t.ticket`, plan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Verify retained material before reserving a process. The previous plan
// reference and the existing plan reader supply the checked ticket contents.
func (s *Store) PrepareDetailTurn(need DetailNeed) (DetailCall, error) {
	if !completeRefs(need.Key, need.Amount, need.Reason, need.Plan) {
		return DetailCall{}, ErrAttempt
	}
	raw, err := s.project.Revision(need.Plan)
	if err != nil {
		return DetailCall{}, err
	}
	var plan ImplementationPlan
	if err = json.Unmarshal([]byte(raw), &plan); err != nil {
		return DetailCall{}, err
	}
	input, err := s.PlannerInput(plan.PlanningRequest)
	if err != nil {
		return DetailCall{}, err
	}
	if input.PreviousPlan != need.Plan {
		return DetailCall{}, ErrStale
	}
	if err = s.ensurePlanWaits(); err != nil {
		return DetailCall{}, err
	}
	ids, err := detailCandidates(s.db, need.Plan)
	if err != nil {
		return DetailCall{}, err
	}
	if len(ids) == 0 {
		return DetailCall{}, ErrStale
	}
	return DetailCall{need, plan.PlanningRequest, ids}, nil
}

func (s *Store) TakeDetailTurn(target PlannerTarget, c DetailCall, evidence string) (Reservation, error) {
	// The recall is not a new job or a release recheck. Keep it out of the
	// sequence of planning assignments that determines plannerFor.
	return s.reservePlanner(target, "detail-"+c.need.Plan, evidence, func(tx *sql.Tx) error {
		if err := plannerFor(tx, target.Session, c.request); err != nil {
			return err
		}
		if err := checkCurrentPlanning(tx, c.request); err != nil {
			return err
		}
		ids, err := detailCandidates(tx, c.need.Plan)
		if err != nil {
			return err
		}
		if len(ids) == 0 || !slices.Equal(ids, c.candidates) {
			return ErrStale
		}
		candidates, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO detail_turns(evidence,request,plan,amount,reason,candidates)
   SELECT ?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM detail_turns d JOIN planner_recalls r USING(evidence)
   WHERE r.not_started IS NULL AND (d.request=? OR (d.plan IN (SELECT pinned FROM order_plans WHERE current=?) AND d.detail IS NULL AND d.exhausted IS NULL)))`, evidence, c.need.Key, c.need.Plan, c.need.Amount, c.need.Reason, string(candidates), c.need.Key, c.need.Plan)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrReserved
		}
		return err
	})
}

// A new applicable detail, not a replay of an old order or a process exit,
// answers the need. Additional orders on the same turn are ordinary Detail calls.
func answerDetailNeed(tx *sql.Tx, ticket, revision string) error {
	// A planner may also revise existing detail in the same turn. That does
	// not answer a need for more work unless that order was stale or missing.
	_, err := tx.Exec(`UPDATE detail_turns SET detail=? WHERE detail IS NULL AND exhausted IS NULL
  AND ? IN (SELECT value FROM json_each(candidates))
  AND plan IN (SELECT pinned FROM detail_waits,json_each(plans) JOIN order_plans ON current=value WHERE revision=?)
  AND evidence IN (SELECT evidence FROM planner_recalls WHERE confirmed IS NOT NULL)`, revision, ticket, revision)
	return err
}

func (s *Store) Exhausted(actor project.Session, key, reason string) error {
	if !completeRefs(key, reason) {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		var allowed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND home=? AND session=?)`, Planner, actor.Home, actor.ID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrAuthority
		}
		res, err := tx.Exec(`UPDATE detail_turns SET exhausted=? WHERE detail IS NULL AND (exhausted IS NULL OR exhausted=?)
   AND request=? AND evidence IN (SELECT evidence FROM planner_recalls WHERE confirmed IS NOT NULL)`, reason, reason, key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return ErrAttempt
		}
		return err
	})
}

func latestDetailTurn(tx *sql.Tx, plan string, continuity bool) (*DetailTurn, error) {
	match := "plan=?1"
	if continuity {
		match = "(plan=?1 OR plan IN (SELECT pinned FROM order_plans WHERE current=?1))"
	}
	var d DetailTurn
	err := tx.QueryRow(`SELECT request,plan,amount,reason,evidence,reserved,coalesce(confirmed,''),coalesce(detail,''),coalesce(exhausted,'')
 FROM detail_turns d JOIN planner_recalls r USING(evidence) WHERE `+match+` AND not_started IS NULL ORDER BY r.rowid DESC LIMIT 1`, plan).Scan(&d.Key, &d.Plan, &d.Amount, &d.Reason, &d.Evidence, &d.Reserved, &d.Confirmed, &d.Detail, &d.Exhausted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}
