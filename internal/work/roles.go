package work

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gui2/internal/project"
)

// These queries say what the recorded decisions before and around tickets make
// due. None of them decides anything: a start still makes its own claim.

const currentOffer = `(SELECT * FROM architecture_offers o WHERE NOT EXISTS (SELECT 1 FROM architecture_offers n WHERE n.previous=o.revision))`

func strs(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var item string
		if err = rows.Scan(&item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// FirstStart is a role that a recorded decision calls for and nobody has
// started. Kind says which one, and what else is set.
type FirstStart struct {
	Job, Kind                     string
	Entry                         Entry           // Coordinator and Architecture, with the assignment in force
	Revision, Assignment, Release string          // Design, in the current architecture
	Planning                      PlanningRequest // Planning
	Review                        ReviewJob       // FunctionalQA and CodeReview
}

// FirstStarts lists them: the two roles that production begins with, a designer
// for the oldest release, the planner, and the reviews that an acceptance or the
// manager asked for.
func (s *Store) FirstStarts() (due []FirstStart, problem error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	e, err := entry(tx, s.project.Manager)
	if err != nil || e == nil {
		return nil, err
	}
	started, err := strs(tx, `SELECT job FROM initial_launches WHERE not_started IS NULL`)
	if err != nil {
		return nil, err
	}
	add := func(f FirstStart) {
		if !slices.Contains(started, f.Job) {
			due = append(due, f)
		}
	}
	if e.AssignmentRevision, err = assignmentInForce(tx, *e); err != nil {
		return nil, err
	}
	add(FirstStart{Job: e.CoordinatorJob, Kind: Coordinator, Entry: *e})
	add(FirstStart{Job: e.ArchitectureJob, Kind: Architecture, Entry: *e})
	designs, err := designsDue(tx)
	problem = errors.Join(problem, err)
	if i := slices.IndexFunc(designs, func(d designDue) bool { return !d.returned }); i >= 0 {
		d := designs[i]
		add(FirstStart{Job: designJob(d.decision), Kind: Design, Revision: d.revision, Assignment: d.assignment, Release: d.decision})
	}
	plans, err := planningDue(tx)
	problem = errors.Join(problem, err)
	if len(plans) != 0 {
		add(FirstStart{Job: Planner, Kind: Planning, Planning: plans[0]})
	}
	reviews, err := reviewJobs(tx, false, true)
	for _, r := range reviews {
		add(FirstStart{Job: r.Job, Kind: r.Kind, Review: r.ReviewJob})
	}
	return due, errors.Join(problem, err)
}

// Assign follows the recorded decisions. A designer or planner that is already
// there gets its next assignment, one design at a time, and Owed has it from
// then on. Assign returns the roles that need a first start.
func (s *Store) Assign() ([]FirstStart, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	designs, problem := designsDue(tx)
	plans, err := planningDue(tx)
	tx.Rollback() // Each claim below makes its own.
	problem = errors.Join(problem, err, give(designs, func(d designDue) error {
		if !d.returned {
			return nil // It needs a first start.
		}
		return s.ReturnDesign(d.decision)
	}), give(plans, s.AssignPlanning))
	due, err := s.FirstStarts()
	return due, errors.Join(problem, err)
}

// give goes through what is due until a claim holds. One that is refused does
// not stand in front of the next.
func give[T any](due []T, claim func(T) error) (problem error) {
	for _, d := range due {
		err := claim(d)
		if err == nil {
			break
		}
		if !Refused(err) {
			problem = errors.Join(problem, err)
		}
	}
	return problem
}

// designDue is a design the manager released, or one returned to its designer.
type designDue struct {
	decision, revision, assignment string
	returned                       bool
}

// designsDue lists them, oldest decision first, while no design is under way.
func designsDue(tx *sql.Tx) ([]designDue, error) {
	rows, err := tx.Query(`SELECT ref,revision,assignment,returned FROM (
 SELECT r.ref,a.revision,a.assignment,0 AS returned,r.reviewed FROM ` + currentOffer + ` JOIN design_state a USING(revision) JOIN design_reviews r ON r.ref=a.review
  WHERE r.decision='release' AND NOT EXISTS(SELECT 1 FROM design_starts WHERE review=r.ref)
 UNION ALL SELECT p.ref,'','',1,p.reviewed FROM planning_reviews p JOIN design_starts s ON s.review=p.source AND json_extract(s.finished,'$.Output')=p.output
  WHERE p.decision='return' AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=p.output AND n.rowid>p.rowid))
 WHERE NOT EXISTS(SELECT 1 FROM design_starts WHERE finished IS NULL) ORDER BY julianday(reviewed)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []designDue
	for rows.Next() {
		var d designDue
		if err = rows.Scan(&d.decision, &d.revision, &d.assignment, &d.returned); err != nil {
			return nil, err
		}
		due = append(due, d)
	}
	return due, rows.Err()
}

// Owed is an assignment that a role has not finished. Decision is what gave it
// to a role that was already there; a role that started with it knows it.
type Owed struct {
	Job, Kind, Subject, Decision, Reason string
	Session                              *project.Session // nil if its start was never confirmed
}

// What a role starts with, owes or judges.
const (
	Coordinator  = "coordinator"
	Architecture = "architecture"
	Design       = "design"
	Planning     = "plan"
	Confirm      = "confirm"
	Review       = "review"
)

func (s *Store) Owed() ([]Owed, error) {
	rows, err := s.db.Query(`WITH live AS (SELECT * FROM initial_launches WHERE not_started IS NULL)
 SELECT job,'architecture','','','',home,session FROM live JOIN production_entry ON job=architecture WHERE NOT EXISTS(SELECT 1 FROM architecture_offers)
 UNION ALL SELECT l.job,'architecture',r.assignment,r.ref,r.reason,home,session FROM ` + currentOffer + ` o JOIN design_state a USING(revision)
  JOIN design_reviews r ON r.ref=a.review JOIN live l USING(job) WHERE r.decision='return'
 UNION ALL SELECT l.job,'design',coalesce(b.output,d.assignment),coalesce(b.decision,''),coalesce(p.reason,''),home,session FROM design_starts d
  JOIN live l ON l.job='` + designJob("") + `'||d.review LEFT JOIN design_returns b ON b.review=d.review AND b.replacement IS NULL
  LEFT JOIN planning_reviews p ON p.ref=b.decision WHERE d.finished IS NULL
 UNION ALL SELECT l.job,'plan',r.output,CASE WHEN o.first THEN '' ELSE o.release END,coalesce(o.previous,''),home,session FROM open_planning o
  JOIN planning_reviews r ON r.ref=o.release JOIN live l ON l.job='` + Planner + `'
 UNION ALL SELECT l.job,'review',l.job,'','',home,session FROM live l WHERE (l.job LIKE '` + FunctionalQA + `:%' OR l.job LIKE '` + CodeReview + `:%')
  AND NOT EXISTS(SELECT 1 FROM review_reports r WHERE r.job=l.job)
 UNION ALL SELECT r.job,'review',json_extract(n.observation,'$.Combined'),f.decision,
  coalesce(json_extract(t.details,'$.PostAcceptance.ClosingCondition'),json_extract(t.details,'$.BeforeAcceptance.ClosingCondition')),l.home,l.session
  FROM finding_fixes f JOIN completions c USING(ticket) JOIN landings n USING(ticket,attempt) JOIN tickets t USING(ticket)
  JOIN finding_decisions d ON d.revision=f.decision JOIN review_reports r ON r.revision=d.report JOIN live l ON l.evidence=r.launch
  WHERE NOT EXISTS(SELECT 1 FROM finding_rechecks k WHERE k.decision=f.decision) AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=f.decision)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Owed
	for rows.Next() {
		var o Owed
		var home, id sql.NullString
		if err = rows.Scan(&o.Job, &o.Kind, &o.Subject, &o.Decision, &o.Reason, &home, &id); err != nil {
			return nil, err
		}
		if id.Valid {
			o.Session = &project.Session{Home: home.String, ID: id.String}
		}
		result = append(result, o)
	}
	return result, rows.Err()
}

// handedIn is work that waits for the manager's judgment. Fact changes when
// there is something new to judge, not with every wording.
func handedIn(tx *sql.Tx) ([]Judgment, error) {
	result, err := judgments(tx, `SELECT 'architecture','manager',revision,(SELECT coalesce(group_concat(assignment,', '),'') FROM design_state WHERE revision=o.revision AND review IS NULL),'','',revision,0 FROM `+currentOffer+` o
 UNION ALL SELECT 'design','manager',output,assignment,'','',output,0 FROM (SELECT json_extract(finished,'$.Output') AS output,assignment FROM design_starts WHERE finished IS NOT NULL)
  WHERE output NOT IN (SELECT output FROM planning_reviews)
 UNION ALL SELECT 'plan','manager',p.job||(SELECT group_concat(x,' ') FROM (SELECT ticket||'='||basis AS x FROM ticket_versions WHERE revision=p.revision
  UNION ALL SELECT c.stage||'>'||c.ticket||'='||v.basis FROM shared_coverage c JOIN ticket_versions v ON v.revision=c.owner_plan AND v.ticket=c.ticket WHERE c.revision=p.revision ORDER BY 1)),
  p.previous,'','',p.revision,0 FROM effective_plans p
 UNION ALL SELECT * FROM (SELECT 'confirm','manager',v.ref,(SELECT group_concat(x,', ') FROM (
  SELECT 'ticket '||ticket AS x FROM `+resting+` WHERE output=v.output AND review<>v.ref
  UNION SELECT 'stage '||c.stage FROM normal_coverage c JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision JOIN acceptances a ON a.stage=r.stage AND a.revision=r.revision
   WHERE c.revision=v.output AND r.review<>v.ref AND NOT EXISTS(SELECT 1 FROM prerequisite_reviews q WHERE q.stage=r.stage AND q.revision=r.revision AND q.review=v.ref) ORDER BY 1)) AS rest,'','',p.revision,0
  FROM effective_plans p JOIN planner_turns t USING(job) JOIN planning_reviews v ON v.ref=t.release WHERE p.job NOT IN (SELECT job FROM open_planning)
  AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=v.output AND n.rowid>v.rowid)) WHERE rest IS NOT NULL`)
	for i, j := range result { // What identifies a plan is long.
		_, basis, _ := strings.Cut(j.Fact, " ")
		result[i].Fact = fmt.Sprintf("%s %x", j.Kind, sha256.Sum256([]byte(basis)))
	}
	return result, err
}

// Judgment is something a role has to decide or know. To names that role and
// Fact identifies the matter, which concerns Subject.
type Judgment struct {
	Kind, To, Fact, Subject, Design, Version, Revision string
	Number                                             int
}

const (
	Assessable = "assessable" // every planned ticket of a stage is complete
	Accepted   = "accepted"
	Unstaffed  = "slots" // orders are ready and no implementer may start
	Findings   = "findings"
	Referred   = "referred"
	ToCorrect  = "correct"    // the manager's decision, which the coordinator orders
	Unresolved = "unresolved" // a fix did not meet its closing condition
	Withdrawn  = "withdrawn"  // the manager withdrew a fix that had started
)

// Judgments lists what each role has to be told once. It is no list of what is
// still open: some of it stays here after the matter is settled.
func (s *Store) Judgments() ([]Judgment, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	handed, err := handedIn(tx)
	if err != nil {
		return nil, err
	}
	// A referred finding is the manager's from then on.
	const referred = `EXISTS(SELECT 1 FROM finding_decisions o WHERE o.report=d.report AND o.number=d.number AND o.disposition='refer')`
	result, err := judgments(tx, `SELECT 'accepted','manager',a.stage,c.stage,a.revision,a.integrated,'',0 FROM acceptances a
  JOIN (SELECT DISTINCT release_key,stage FROM normal_coverage) c ON c.release_key=a.stage
 UNION ALL SELECT 'slots','manager',coalesce(a.decision,''),coalesce(a.slots,'not set'),'','','',0 FROM production_entry LEFT JOIN production_allowance a USING(singleton)
  WHERE coalesce(a.slots,0)=0 AND EXISTS(SELECT 1 FROM ticket_details WHERE ticket NOT IN (SELECT ticket FROM tickets))
 UNION ALL SELECT 'findings','coordinator',job,job,'','',revision,findings FROM review_reports WHERE findings>0
 UNION ALL SELECT 'referred','manager',d.revision,r.job,'','',d.report,d.number FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
  WHERE d.disposition='refer' AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=d.revision)
 UNION ALL SELECT 'correct','coordinator',d.revision,r.job,'','',d.revision,d.number FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
  WHERE d.disposition='correct' AND `+referred+` AND d.revision NOT IN (SELECT decision FROM finding_fixes)
  AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=d.revision)
 UNION ALL SELECT 'unresolved',CASE WHEN `+referred+` THEN 'manager' ELSE 'coordinator' END,k.decision,r.job,'','',k.revision,d.number FROM finding_rechecks k JOIN finding_decisions d ON d.revision=k.decision
  JOIN review_reports r ON r.revision=d.report WHERE k.result='unresolved'
  AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=k.decision AND julianday(n.recorded)>julianday(k.recorded))
 UNION ALL SELECT 'withdrawn','coordinator',d.revision,r.job,'','','',d.number FROM finding_fixes f JOIN withdrawn USING(ticket) JOIN finding_decisions d ON d.revision=f.decision
  JOIN review_reports r ON r.revision=d.report WHERE NOT `+referred+` AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=d.revision)`)
	if err != nil {
		return nil, err
	}
	// A stage can be judged once nothing planned or ordered for it is open.
	open, err := judgments(tx, `SELECT DISTINCT 'assessable','coordinator','design:'||w.output||':'||w.stage,w.stage,w.output,'','',0 FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 WHERE NOT EXISTS(SELECT 1 FROM acceptances a WHERE a.stage='design:'||w.output||':'||w.stage)`)
	if err != nil {
		return nil, err
	}
	for _, j := range open {
		ref := StageRef{j.Subject, j.Design}
		// Which version has everything is for the assessment to verify. The
		// stage can be judged again when what it rests on was confirmed again.
		var basis []string
		var failed error
		_, problem := stageReady(tx, ref, func(v StageVersion) bool {
			confirmed, err := prerequisiteReview(tx, v.StageRef)
			basis, failed = append(basis, confirmed), errors.Join(failed, err)
			return true
		})
		if failed != nil {
			return nil, failed
		}
		review, err := normalReview(tx, ref)
		if problem == nil && err == nil {
			problem = currentNormalReview(tx, ref.Revision, review)
		}
		if Refused(problem) {
			continue
		}
		if err = errors.Join(problem, err); err != nil {
			return nil, err
		}
		var unfinished int
		err = tx.QueryRow(`SELECT count(*)-count(completed),coalesce((SELECT json_extract(l.observation,'$.Combined') FROM completions d JOIN landings l USING(ticket,attempt)
  JOIN tickets t USING(ticket) WHERE `+stageTickets(true, true)+` ORDER BY julianday(l.observed) DESC LIMIT 1),'') FROM tickets t WHERE `+stageTickets(true, true),
			ref.Stage, ref.Revision, ref.Stage, ref.Revision).Scan(&unfinished, &j.Version)
		if err != nil {
			return nil, err
		}
		if unfinished != 0 {
			continue
		}
		slices.Sort(basis)
		j.Fact += " at " + j.Version + " after " + strings.Join(append(slices.Compact(basis), review), " ")
		result = append(result, j)
	}
	return append(handed, result...), nil
}

func judgments(tx *sql.Tx, query string) ([]Judgment, error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Judgment
	for rows.Next() {
		var j Judgment
		if err = rows.Scan(&j.Kind, &j.To, &j.Fact, &j.Subject, &j.Design, &j.Version, &j.Revision, &j.Number); err != nil {
			return nil, err
		}
		j.Fact = j.Kind + " " + j.Fact
		result = append(result, j)
	}
	return result, rows.Err()
}

// Demand is a need for more orders than are prepared.
type Demand struct {
	Slots, Ready int
	Unordered    []string // planned tickets without a current order
	Planner      project.Session
	Fact         string // changes with each answer of the planner
}

// supply is what the planner's word that it can prepare no more depends on.
const supply = `(SELECT count(*) FROM tickets WHERE completed IS NOT NULL)||' '||(SELECT count(*) FROM withdrawn)||' '||coalesce((SELECT group_concat(revision,' ') FROM (SELECT revision FROM effective_plans ORDER BY revision)),'')`

// Demand returns nil if enough is prepared, nothing can be prepared now, the
// planner owes a plan first, or it has said that it can prepare no more yet.
func (s *Store) Demand(have Supply, reserve int) (*Demand, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	d := Demand{Ready: len(have.Ready) + have.More}
	if d.Slots, err = productionRoom(tx); err != nil || d.Slots == 0 || d.Ready >= reserve {
		if err != nil && Refused(err) {
			err = nil
		}
		return nil, err
	}
	var done bool
	err = tx.QueryRow(`SELECT home,session,(SELECT count(*) FROM ticket_details)||' '||(SELECT count(*) FROM exhausted)||' '||`+supply+`,
 EXISTS(SELECT 1 FROM open_planning) OR coalesce((SELECT supply FROM exhausted ORDER BY rowid DESC LIMIT 1)=`+supply+`,0)
 FROM initial_launches WHERE job=? AND session IS NOT NULL`, Planner).Scan(&d.Planner.Home, &d.Planner.ID, &d.Fact, &done)
	if errors.Is(err, sql.ErrNoRows) || err != nil || done {
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return nil, err
	}
	// Nobody can order from a design that is held, returned or replaced.
	plans, err := planningRequests(tx, `SELECT p.job,r.output,t.release FROM effective_plans p JOIN planner_turns t USING(job) JOIN planning_reviews r ON r.ref=t.release`)
	if err != nil {
		return nil, err
	}
	released, err := json.Marshal(plans)
	if err != nil {
		return nil, err
	}
	stale, err := json.Marshal(have.Stale)
	if err != nil {
		return nil, err
	}
	d.Unordered, err = strs(tx, `WITH prepared AS (`+currentDetails+`) SELECT t.ticket FROM plan_waits t JOIN effective_plans p ON p.revision=t.plan
 WHERE CASE WHEN t.ticket IN (SELECT ticket FROM normal_claims) THEN t.ticket IN (SELECT ticket FROM withdrawn)
  ELSE t.ticket NOT IN (SELECT ticket FROM prepared) OR t.ticket IN (SELECT value FROM json_each(?)) END
 GROUP BY t.ticket HAVING min(p.job IN (SELECT json_extract(value,'$.Job') FROM json_each(?))) ORDER BY t.ticket`, string(stale), string(released))
	if err != nil || len(d.Unordered) == 0 {
		return nil, err
	}
	d.Fact = fmt.Sprintf("%x", sha256.Sum256([]byte(d.Fact+" "+strings.Join(d.Unordered, " "))))
	return &d, nil
}

// Exhausted records that the planner can prepare no more orders for now.
func (s *Store) Exhausted(actor project.Session, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reason required")
	}
	return s.change(func(tx *sql.Tx) error {
		var allowed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND home=? AND session=?)`, Planner, actor.Home, actor.ID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrAuthority
		}
		_, err := tx.Exec(`INSERT INTO exhausted(reason,supply,recorded) SELECT ?,`+supply+`,?`, reason, now())
		return err
	})
}

// OwedAnswer says that this conversation has asked something since it last took
// a message. That is how a role waits: unlike a worker it has no command to.
func (s *Store) OwedAnswer(session project.Session) (bool, error) {
	heard, err := s.Heard(session)
	if err != nil {
		return false, err
	}
	var owed bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE sender_home=? AND sender=? AND id>? AND reply_to IS NULL)`, session.Home, session.ID, heard).Scan(&owed)
	return owed, err
}
