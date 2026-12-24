package work

import (
	"database/sql"
	"time"
)

// Span is a time that has not ended if To is zero.
type Span struct{ From, To time.Time }

// OpenWork has the times in which a ticket was in a plan in force, or ordered
// without one, and no implementer had had it yet; and those in which it waited
// for another one. A ticket can have several, also at the same time. Whether it
// could have started then is not looked at.
func (s *Store) OpenWork() ([]Span, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// attempt is the one that ends the wait. What replaces a plan is the next one
	// of its job, or the first of a later job for the same design.
	all, err := list(tx, func(r *sql.Rows, o *Span) error { return r.Scan(moment{&o.From}, moment{&o.To}) }, `WITH open AS (
 SELECT t.ticket,1 AS attempt,p.recorded AS since,(SELECT n.recorded FROM plans n JOIN planner_assignments m USING(job) JOIN planning_reviews s ON s.ref=m."release"
   WHERE n.previous=p.revision AND n.job=p.job OR s.source=r.source AND m.rowid>a.rowid ORDER BY julianday(n.recorded) LIMIT 1) AS until
  FROM plan_tickets t JOIN plans p USING(revision) JOIN planner_assignments a USING(job) JOIN planning_reviews r ON r.ref=a."release"
 UNION ALL SELECT ticket,1,recorded,(SELECT recorded FROM (SELECT recorded FROM ticket_details WHERE ticket=d.ticket AND previous=d.revision
   UNION ALL SELECT recorded FROM orders_taken_back WHERE revision=d.revision) ORDER BY julianday(recorded) LIMIT 1)
  FROM ticket_details d WHERE revision IN `+orderedUndesigned+`
 UNION ALL SELECT ticket,1,ordered,(SELECT recorded FROM finding_decisions WHERE previous=f.decision) FROM finding_fixes f
 UNION ALL SELECT ticket,attempt+1,recorded,NULL FROM taken)
SELECT since,coalesce((SELECT at FROM (SELECT o.until AS at UNION ALL SELECT started FROM attempts WHERE ticket=o.ticket AND attempt=o.attempt
  UNION ALL SELECT recorded FROM started_decisions WHERE ticket=o.ticket AND decision='withdraw') WHERE at IS NOT NULL ORDER BY julianday(at) LIMIT 1),'') FROM open o`)
	var result []Span
	for _, o := range all {
		if o.To.IsZero() || o.To.After(o.From) { // A later plan can still have a started ticket.
			result = append(result, o)
		}
	}
	return result, err
}
