package work

import (
	"database/sql"
	"time"
)

// Recorded says when each conversation recorded something or sent a message, by
// its session. What GUI 2 did by itself is nobody's. Whoever adds a command that
// records something adds it here. Only the planner's answer that nothing
// more can be prepared is left out, as it is no result.
//
// The records do not say who took a ticket from its implementer or withdrew it.
// The manager and the coordinator may, so it counts for both. An order without a
// design counts for `planner` and the architect likewise. Of a commit that
// was submitted again while it waited they have the last time only.
func (s *Store) Recorded() (map[string][]time.Time, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	type record struct {
		by string
		at time.Time
	}
	all, err := list(tx, func(r *sql.Rows, c *record) error { return r.Scan(&c.by, moment{&c.at}) }, `WITH
 of(job,evidence,session) AS (SELECT job,evidence,session FROM initial_launches WHERE session IS NOT NULL),
 manager(session) AS (SELECT manager_id FROM production_entry),
 coordinator(session) AS (SELECT session FROM of JOIN production_entry ON job=coordinator),
 architect(session) AS (SELECT session FROM of JOIN production_entry ON job=architecture)
SELECT sender,sent FROM messages WHERE sender<>''
 UNION ALL SELECT session,registered FROM waits JOIN targets USING(ticket,attempt)
 UNION ALL SELECT who,submitted FROM merges
 UNION ALL SELECT session,recorded FROM production_changes WHERE session IS NOT NULL
 UNION ALL SELECT session,recorded FROM orders_taken_back
 UNION ALL SELECT relay_id,accepted FROM acceptances
 UNION ALL SELECT decided_by,recorded FROM finding_decisions
 UNION ALL SELECT session,offered FROM architecture_offers JOIN of USING(job)
 UNION ALL SELECT session,recorded FROM interface_comparisons JOIN of ON job=parent
 UNION ALL SELECT session,json_extract(receipt,'$.Offered') FROM (SELECT review,finished AS receipt FROM design_starts WHERE finished IS NOT NULL
  UNION ALL SELECT review,prior FROM design_returns) JOIN of ON job='design-'||review
 UNION ALL SELECT session,recorded FROM review_reports JOIN of ON evidence=launch
 UNION ALL SELECT session,k.recorded FROM finding_rechecks k JOIN finding_decisions d ON d.revision=k.decision
  JOIN review_reports r ON r.revision=d.report JOIN of ON evidence=r.launch
 UNION ALL SELECT session,at FROM manager,(SELECT recorded AS at FROM production_entry UNION ALL SELECT recorded FROM assignment_changes
  UNION ALL SELECT reviewed FROM design_reviews UNION ALL SELECT reviewed FROM planning_reviews
  UNION ALL SELECT requested FROM code_requests WHERE job LIKE '`+CodeReview+`:request:%')
 UNION ALL SELECT session,at FROM coordinator,(SELECT ordered AS at FROM finding_fixes UNION ALL SELECT recorded FROM first_lists)
 UNION ALL SELECT session,recorded FROM (SELECT planner AS job,recorded FROM plans JOIN planner_assignments USING(job)
  UNION ALL SELECT coalesce((SELECT a.planner FROM detail_waits w,json_each(w.plans) j JOIN plan_tickets t ON t.revision=j.value AND t.ticket=d.ticket
   JOIN plans p ON p.revision=t.revision JOIN planner_assignments a USING(job) WHERE w.revision=d.revision),'`+Planner+`'),recorded FROM ticket_details d) JOIN of USING(job)
 UNION ALL SELECT session,recorded FROM architect,ticket_details WHERE revision IN `+orderedUndesigned+`
 UNION ALL SELECT session,at FROM (SELECT session FROM manager UNION SELECT session FROM coordinator),
  (SELECT recorded AS at FROM taken UNION ALL SELECT recorded FROM started_decisions)`)
	result := map[string][]time.Time{}
	for _, c := range all {
		result[c.by] = append(result[c.by], c.at)
	}
	return result, err
}
