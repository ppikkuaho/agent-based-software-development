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
	Entry                         Entry           // Coordinator, Architecture and TestEngineer, with the assignment in force
	Revision, Assignment, Release string          // Design, in the current architecture
	Planning                      PlanningRequest // Planning
	Review                        ReviewJob       // FunctionalQA and CodeReview
}

// FirstStarts lists them: the two roles that production begins with, a designer
// for each release, the planner, the reviews that an acceptance or the manager
// asked for, and the test engineer once a long test has ended.
func (s *Store) FirstStarts() (due []FirstStart, problem error) {
	tried, err := s.Tried()
	if err != nil {
		return nil, err
	}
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
	if tried {
		add(FirstStart{Job: TestEngineer, Kind: TestEngineer, Entry: *e})
	}
	designs, err := designsDue(tx)
	problem = errors.Join(problem, err)
	for _, d := range designs {
		if !d.returned {
			add(FirstStart{Job: designJob(d.decision), Kind: Design, Revision: d.revision, Assignment: d.assignment, Release: d.decision})
		}
	}
	plans, err := planningDue(tx)
	problem = errors.Join(problem, err)
	if len(plans) != 0 {
		add(FirstStart{Job: Planner, Kind: Planning, Planning: plans[0]})
	}
	reviews, err := reviewJobs(tx)
	for _, r := range reviews {
		if len(r.ToCome) == 0 {
			add(FirstStart{Job: r.Job, Kind: r.Kind, Review: r.ReviewJob})
		}
	}
	return due, errors.Join(problem, err)
}

// Assign follows the recorded decisions. Every returned design goes back to its
// designer, and a planner that is already there gets its next design, one at a
// time. Owed has them from then on. Assign returns the roles that need a first start.
func (s *Store) Assign() ([]FirstStart, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	designs, problem := designsDue(tx)
	plans, err := planningDue(tx)
	tx.Rollback() // Each claim below makes its own.
	problem = errors.Join(problem, err, give(plans, s.AssignPlanning))
	for _, d := range designs {
		if !d.returned {
			continue // It needs a first start.
		}
		if err := s.ReturnDesign(d.decision); !Refused(err) {
			problem = errors.Join(problem, err)
		}
	}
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

// designsDue lists them, oldest decision first.
func designsDue(tx *sql.Tx) ([]designDue, error) {
	rows, err := tx.Query(`SELECT ref,revision,assignment,returned FROM (
 SELECT r.ref,a.revision,a.assignment,0 AS returned,r.reviewed FROM ` + currentOffer + ` JOIN design_state a USING(revision) JOIN design_reviews r ON r.ref=a.review
  WHERE r.decision='release' AND NOT EXISTS(SELECT 1 FROM design_starts WHERE review=a.designer)
 UNION ALL SELECT p.ref,'','',1,p.reviewed FROM planning_reviews p JOIN design_starts s ON s.review=p.source AND json_extract(s.finished,'$.Output')=p.output
  WHERE p.decision='return' AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=p.output AND n.rowid>p.rowid))
 ORDER BY julianday(reviewed)`)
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
	Review       = "review"
	TestEngineer = "test-engineer" // also its job; it owes nothing, so it is never reminded
)

func (s *Store) Owed() ([]Owed, error) {
	rows, err := s.db.Query(`WITH live AS (SELECT * FROM initial_launches WHERE not_started IS NULL)
 SELECT job,'architecture','','','',home,session FROM live JOIN production_entry ON job=architecture WHERE NOT EXISTS(SELECT 1 FROM architecture_offers)
 UNION ALL SELECT l.job,'architecture',r.assignment,r.ref,r.reason,home,session FROM ` + currentOffer + ` o JOIN design_state a USING(revision)
  JOIN design_reviews r ON r.ref=a.review JOIN live l USING(job) WHERE r.decision='return'
 UNION ALL SELECT l.job,'design',coalesce(b.output,d.assignment),coalesce(b.decision,''),coalesce(p.reason,''),home,session FROM design_starts d
  JOIN live l ON l.job='` + designJob("") + `'||d.review LEFT JOIN design_returns b ON b.review=d.review AND b.replacement IS NULL
  LEFT JOIN planning_reviews p ON p.ref=b.decision WHERE d.finished IS NULL
 UNION ALL SELECT l.job,'plan',r.output,CASE WHEN o.first THEN '' ELSE o.release END,'',home,session FROM open_planning o
  JOIN planning_reviews r ON r.ref=o.release JOIN live l ON l.job=o.planner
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
  p.previous,'','',p.revision,0 FROM effective_plans p`)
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
	ToCome                                             []string // of an accepted small stage: the others that its QA still waits for
}

const (
	Assessable = "assessable" // everything planned for a stage is on main
	Accepted   = "accepted"
	Findings   = "findings"
	Referred   = "referred"
	ToCorrect  = "correct"    // the manager's decision, which the coordinator orders
	Unresolved = "unresolved" // a fix did not meet its closing condition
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
	// The queries below pass over an outcome that nobody knows. This does not.
	reviews, _, err := s.reviewed(tx)
	if err != nil {
		return nil, err
	}
	result, err := judgments(tx, `SELECT 'accepted','manager',a.stage,c.stage,a.revision,a.integrated,'',0 FROM acceptances a
  JOIN (SELECT DISTINCT release_key,stage FROM normal_coverage) c ON c.release_key=a.stage
 UNION ALL SELECT 'findings','coordinator',job,job,'','',revision,findings FROM review_reports WHERE findings>0
 UNION ALL SELECT 'referred','manager',d.revision,r.job,'','',d.report,d.number FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
  WHERE d.disposition='refer' AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=d.revision)
 UNION ALL SELECT 'correct','coordinator',d.revision,r.job,'','',d.revision,d.number FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
  WHERE d.disposition='correct' AND d.decided_by=(SELECT manager_id FROM production_entry) AND d.revision NOT IN (SELECT decision FROM finding_fixes)
  AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=d.revision)
 UNION ALL SELECT 'unresolved',CASE WHEN `+managersFinding+` THEN 'manager' ELSE 'coordinator' END,k.decision,r.job,'','',k.revision,d.number FROM finding_rechecks k JOIN finding_decisions d ON d.revision=k.decision
  JOIN review_reports r ON r.revision=d.report WHERE k.result='unresolved'
  AND NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=k.decision AND julianday(n.recorded)>julianday(k.recorded))`)
	if err != nil {
		return nil, err
	}
	for i, j := range result {
		if j.Kind != Accepted {
			continue
		}
		for _, r := range reviews {
			if r.Kind == FunctionalQA && r.covers(StageRef{j.Subject, j.Design}) {
				result[i].ToCome = r.ToCome
			}
		}
	}
	ripe, err := assessable(tx)
	return append(append(handed, result...), ripe...), err
}

// assessable lists the stages that the coordinator can judge now.
func assessable(tx *sql.Tx) (result []Judgment, err error) {
	open, err := judgments(tx, `SELECT DISTINCT 'assessable','coordinator','design:'||w.output||':'||w.stage,w.stage,w.output,'','',0 FROM stage_work w
 WHERE NOT EXISTS(SELECT 1 FROM acceptances a WHERE a.stage='design:'||w.output||':'||w.stage)`)
	if err != nil {
		return nil, err
	}
	for _, j := range open {
		j.Version, err = judgeable(tx, StageRef{j.Subject, j.Design})
		if Refused(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if j.Fact, err = anew(tx, j.Fact+" at "+j.Version, "?1", j.Design); err != nil {
			return nil, err
		}
		result = append(result, j)
	}
	return result, nil
}

// judgeable refuses a stage that is not ready to be judged: its design is not
// released, something planned or ordered for it is open, or the plan still has a
// withdrawn ticket, with which the coordinator may accept it all the same. The version
// is the last one merged for it. Which one has everything is for the assessment
// to verify.
func judgeable(tx *sql.Tx, ref StageRef) (version string, err error) {
	if _, err = stageReady(tx, ref); err == nil {
		err = released(tx, ref.Revision)
	}
	if err != nil {
		return "", err
	}
	var unfinished int
	err = tx.QueryRow(`SELECT count(*)-count(completed)+(SELECT count(*) FROM stage_work JOIN withdrawn USING(ticket) WHERE stage=? AND output=?),coalesce((SELECT json_extract(l.observation,'$.Combined') FROM completions d JOIN landings l USING(ticket,attempt)
  JOIN tickets t USING(ticket) WHERE `+stageTickets+` ORDER BY julianday(l.observed) DESC LIMIT 1),'') FROM tickets t WHERE `+stageTickets,
		ref.Stage, ref.Revision, ref.Stage, ref.Revision, ref.Stage, ref.Revision).Scan(&unfinished, &version)
	if err == nil && unfinished != 0 {
		err = ErrDependency
	}
	return version, err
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

// Demand is one planner's share of the orders that are missing.
type Demand struct {
	Slots, Ready, More int
	Unordered          []string // its planned tickets without a current order
	Planner            project.Session
	Fact               string // changes with each answer of this planner
}

// leastReady is how many orders should be ready however few implementers may
// work (owner, 2026-12-23: start with 4 and adjust). It is no grant of slots.
const leastReady = 4

// supply is what a planner's word that it can prepare no more depends on: what
// has ended of the tickets it waits for, whoever planned them, its orders, those
// of them that no longer fit because another plan links the ticket, and its plans.
func supply(planner, awaited string) string {
	return `(SELECT count(*) FROM json_each(` + awaited + `) WHERE value IN (SELECT ticket FROM tickets WHERE completed IS NOT NULL UNION SELECT ticket FROM withdrawn))
 ||' '||(SELECT count(*) FROM order_planners WHERE planner=` + planner + `)||' '||(SELECT count(*) FROM orders_taken_back JOIN order_planners USING(revision) WHERE planner=` + planner + `)
 ||' '||(SELECT count(DISTINCT ticket) FROM order_planners WHERE planner=` + planner + ` AND ticket NOT IN (SELECT ticket FROM tickets) AND ticket NOT IN (SELECT ticket FROM (` + currentDetails + `)))
 ||' '||coalesce((SELECT group_concat(revision,' ') FROM (SELECT revision FROM effective_plans JOIN planner_assignments a USING(job) WHERE a.planner=` + planner + ` ORDER BY revision)),'')`
}

// Demands divides what is missing equally among the planners who can order. A
// planner has no part in it if it has nothing to order, owes a plan first or has
// said that it can prepare no more yet. One at work has: whoever asks leaves it out.
func (s *Store) Demands(have Supply) ([]Demand, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ready := len(have.Ready) + have.More
	slots, err := productionRoom(tx)
	more := max(slots, leastReady) - ready
	if err != nil || slots == 0 || more <= 0 {
		if err != nil && Refused(err) {
			err = nil
		}
		return nil, err
	}
	// Nobody can order from a design that is held, returned or replaced.
	plans, err := planningRequests(tx, `SELECT p.job,r.output,t.release FROM effective_plans p JOIN planner_assignments t USING(job) JOIN planning_reviews r ON r.ref=t.release`)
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
	type unordered struct {
		job, ticket string
		planner     project.Session
	}
	tickets, err := list(tx, func(r *sql.Rows, u *unordered) error {
		return r.Scan(&u.job, &u.planner.Home, &u.planner.ID, &u.ticket)
	}, `WITH prepared AS (`+currentDetails+`), unordered AS (SELECT t.ticket FROM plan_waits t JOIN effective_plans p ON p.revision=t.plan
 WHERE t.ticket NOT IN (SELECT ticket FROM taken_back) AND CASE WHEN t.ticket IN (SELECT ticket FROM normal_claims) THEN t.ticket IN (SELECT ticket FROM withdrawn)
  ELSE t.ticket NOT IN (SELECT ticket FROM prepared) OR t.ticket IN (SELECT value FROM json_each(?)) END
 GROUP BY t.ticket HAVING min(p.job IN (SELECT json_extract(value,'$.Job') FROM json_each(?))))
 SELECT l.job,l.home,l.session,u.ticket FROM unordered u JOIN initial_launches l ON l.job=`+plannerOf("u.ticket")+`
 WHERE l.session IS NOT NULL AND l.job NOT IN (SELECT planner FROM open_planning) ORDER BY l.job,u.ticket`, string(stale), string(released))
	if err != nil {
		return nil, err
	}
	var due []Demand
	for len(tickets) != 0 {
		first := tickets[0]
		d := Demand{Slots: slots, Ready: ready, Planner: first.planner}
		for len(tickets) != 0 && tickets[0].job == first.job {
			d.Unordered, tickets = append(d.Unordered, tickets[0].ticket), tickets[1:]
		}
		var done bool
		if d.Fact, done, err = word(tx, first.job, d); err != nil {
			return nil, err
		}
		if !done {
			due = append(due, d)
		}
	}
	for i := range due {
		due[i].More = (more + len(due) - 1) / len(due)
	}
	return due, nil
}

// word names the request to this planner, and says whether its word that it can
// prepare no more still holds. The word does not cover what came after the last
// request to it, also if the word came later: the release of a design with such
// tickets, and the first plan of another planner's design with a stage that one
// of them needs.
func word(tx *sql.Tx, planner string, d Demand) (fact string, holds bool, err error) {
	about, err := json.Marshal(d.Unordered)
	if err != nil {
		return "", false, err
	}
	current := supply("?2", `(SELECT awaited FROM exhausted WHERE planner=?2 ORDER BY rowid DESC LIMIT 1)`)
	const asked = `coalesce((SELECT max(julianday(sent)) FROM messages WHERE about LIKE 'orders %' AND recipient_home=?3 AND recipient=?4),julianday(e.recorded))`
	err = tx.QueryRow(`SELECT (SELECT count(*) FROM exhausted WHERE planner=?2)||' '||`+current+`,coalesce((SELECT supply=`+current+`
 AND NOT EXISTS(SELECT 1 FROM `+designDecisions+` WHERE decision='release' AND assignment IN `+designsOf(plannedOutputs)+` AND julianday(reviewed)>=`+asked+`)
 AND NOT EXISTS(SELECT 1 FROM plans n JOIN planner_assignments a USING(job) JOIN plan_waits s ON s.plan=n.revision
  WHERE n.previous='' AND a.planner<>?2 AND julianday(n.recorded)>`+asked+` AND s.stage IN (SELECT j.value FROM plan_waits w
   JOIN effective_plans o ON o.revision=w.plan JOIN json_each(w.prerequisites) j WHERE w.ticket IN (SELECT value FROM json_each(?1))))
 FROM exhausted e WHERE planner=?2 ORDER BY rowid DESC LIMIT 1),0)`, string(about), planner, d.Planner.Home, d.Planner.ID).Scan(&fact, &holds)
	if err != nil || holds {
		return "", holds, err
	}
	fact, err = anew(tx, fmt.Sprintf("orders %x", sha256.Sum256([]byte(fact+" "+strings.Join(d.Unordered, " ")))), plannedOutputs, string(about))
	return fact, false, err
}

// Exhausted records that this planner can prepare no more orders until one of
// the awaited tickets has ended. It says nothing for the other planners. A name can be that of a ticket still to come,
// but not of one that has ended: nothing would follow, and the planner has to look again.
func (s *Store) Exhausted(actor project.Session, reason string, awaited ...string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reason required")
	}
	return s.change(func(tx *sql.Tx) error {
		var job string
		err := tx.QueryRow(`SELECT job FROM initial_launches WHERE home=? AND session=? AND (job=? OR job IN (SELECT planner FROM planner_assignments))`, actor.Home, actor.ID, Planner).Scan(&job)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAuthority
		}
		if err != nil {
			return err
		}
		names, err := json.Marshal(awaited)
		if err != nil {
			return err
		}
		ended, err := strs(tx, `SELECT ticket||' is already '||CASE WHEN completed IS NULL THEN 'withdrawn' ELSE 'merged' END FROM tickets
 WHERE ticket IN (SELECT value FROM json_each(?)) AND (completed IS NOT NULL OR ticket IN (SELECT ticket FROM withdrawn))`, string(names))
		if err != nil {
			return err
		}
		if len(ended) != 0 {
			return fmt.Errorf("not recorded: %s. Look again at which orders can be prepared now", strings.Join(ended, ", "))
		}
		_, err = tx.Exec(`INSERT INTO exhausted(reason,awaited,supply,recorded,planner) SELECT ?1,?2,`+supply("?4", "?2")+`,?3,?4`, reason, string(names), now(), job)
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
