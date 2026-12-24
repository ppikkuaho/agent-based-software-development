package work

import (
	"database/sql"
	"errors"
	"fmt"

	"gui2/internal/project"
)

// The manager or the coordinator can take a started ticket from its agent.
// Withdrawn, it will not land, and the plan has to do without it. Reassigned,
// its order is ready for another implementer, who can see the earlier worktree.
// Rows with 'keep' are from before 2026-12-24 and say nothing any more.
const startedSchema = `
CREATE TABLE IF NOT EXISTS started_decisions (
 ticket TEXT NOT NULL REFERENCES tickets(ticket), decision TEXT NOT NULL CHECK(decision IN ('keep','withdraw')),
 basis TEXT NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL, PRIMARY KEY(ticket,basis)
);
CREATE TABLE IF NOT EXISTS taken (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL,
 PRIMARY KEY(ticket,attempt), FOREIGN KEY(ticket,attempt) REFERENCES attempts(ticket,attempt)
);
CREATE TEMP VIEW IF NOT EXISTS withdrawn AS SELECT ticket FROM started_decisions WHERE decision='withdraw';
-- What a stage consists of: what the current plan has for it, in that order, and
-- what has started for it, also if a later plan left it out. A ticket can be there twice.
CREATE TEMP VIEW IF NOT EXISTS stage_work AS SELECT w.ticket,w.stage,w.output,w.rowid AS position
  FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 UNION ALL SELECT ticket,stage,revision,NULL FROM normal_coverage WHERE ticket NOT IN (SELECT ticket FROM withdrawn)
  AND revision IN (SELECT output FROM plan_waits JOIN effective_plans e ON e.revision=plan);`

const notTaken = `(a.ticket,a.attempt) NOT IN (SELECT ticket,attempt FROM taken)`

type Ended struct{ Ticket, Reason string }

// End takes a started ticket from its agent, for good or for another one. What
// may already be on its way to main stays: it could get there twice, or be on
// main and in work. A change that only waits is not on its way yet. What an
// earlier build submitted to the merge queue can be on its way in there.
func (s *Store) End(actor project.Session, e Ended, again bool) error {
	if !completeRefs(e.Ticket, e.Reason) {
		return errors.New("the ticket and the reason required")
	}
	return s.change(func(tx *sql.Tx) error {
		if err := s.deliveryActor(tx, actor); err != nil {
			return err
		}
		var attempt int
		var submitted, merging, waits bool
		err := tx.QueryRow(`SELECT attempt,submission IS NOT NULL AND coalesce(json_extract(observation,'$.Failure'),'')='',
 EXISTS(SELECT 1 FROM merges m WHERE m.ticket=a.ticket AND joined IS NOT NULL AND outcome IS NULL),NOT `+notTaken+`
 FROM attempts a JOIN tickets USING(ticket) LEFT JOIN landings USING(ticket,attempt)
 WHERE ticket=? AND completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn) ORDER BY attempt DESC LIMIT 1`, e.Ticket).Scan(&attempt, &submitted, &merging, &waits)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("ticket %s has not started, or it is merged or withdrawn", e.Ticket)
		case err != nil:
			return err
		case submitted:
			return fmt.Errorf("ticket %s is submitted, and its merge has not ended", e.Ticket)
		case merging:
			return fmt.Errorf("the change of ticket %s is being merged", e.Ticket)
		case again && waits:
			return fmt.Errorf("ticket %s waits for another implementer already", e.Ticket)
		case again:
			_, err = tx.Exec(`INSERT INTO taken(ticket,attempt,reason,recorded) VALUES(?,?,?,?)`, e.Ticket, attempt, e.Reason, now())
		default:
			_, err = tx.Exec(`INSERT INTO started_decisions(ticket,decision,basis,reason,recorded) VALUES(?,'withdraw','',?,?)`, e.Ticket, e.Reason, now())
		}
		return err
	})
}

// The manager and the coordinator both decide about started work.
func (s *Store) deliveryActor(q queryer, actor project.Session) error {
	if actor == s.project.Manager {
		return nil
	}
	return coordinator(q, actor)
}

// Lost is a ticket that was taken from Worker, who has to hear of it once.
type Lost struct {
	Ended
	Worker project.Session
}

// Lost leaves out what the build before withdrew. It told of that itself, and
// its rows have a basis.
func (s *Store) Lost() ([]Lost, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return list(tx, func(r *sql.Rows, l *Lost) error { return r.Scan(&l.Ticket, &l.Reason, &l.Worker.Home, &l.Worker.ID) },
		`SELECT ticket,reason,home,session FROM taken JOIN targets USING(ticket,attempt)
 UNION ALL SELECT ticket,reason,home,session FROM started_decisions d JOIN targets a USING(ticket) WHERE decision='withdraw' AND basis=''
  AND attempt=(SELECT max(attempt) FROM targets WHERE ticket=d.ticket) AND `+notTaken)
}

// stillIts refuses whatever the agent of an attempt wants to do on a ticket
// that was taken from it.
func stillIts(q queryer, a Attempt) error {
	var how, reason string
	err := q.QueryRow(`SELECT 'taken from this session',reason FROM taken WHERE ticket=?1 AND attempt=?2
 UNION ALL SELECT 'withdrawn',reason FROM started_decisions WHERE ticket=?1 AND decision='withdraw' LIMIT 1`, a.Ticket, a.Number).Scan(&how, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: ticket %s was %s: %s", ErrAttempt, a.Ticket, how, reason)
}

// ErrHalted is a hold or a return under started work.
var ErrHalted = fmt.Errorf("%w: held or returned", ErrStale)

// halt is a design whose latest decision is a hold or a return, or that of the
// assignment behind it. Started work on it stands still until the design, or
// the one that replaces it, is released.
type halt struct{ design, decision, since string }

// designsOf are the assignments behind these outputs.
func designsOf(outputs string) string {
	return `(SELECT d.assignment FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source WHERE p.output IN (` + outputs + `))`
}

// designDecisions are all about a design, and about the assignment behind it.
const designDecisions = `(SELECT d.assignment,p.decision,p.reviewed FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source
 UNION ALL SELECT assignment,decision,reviewed FROM design_reviews)`

// plannedOutputs are those that the tickets in the list ?1 are planned for.
const plannedOutputs = `SELECT output FROM plan_waits JOIN effective_plans p ON p.revision=plan WHERE ticket IN (SELECT value FROM json_each(?1))`

// ticketOutputs are those behind the ticket ?1.
const ticketOutputs = `SELECT revision FROM tickets WHERE ticket=?1 UNION SELECT revision FROM normal_coverage WHERE ticket=?1`

// halted looks at the decisions under the name of the design. A replacement
// that nobody has decided about leaves the earlier decision in force.
func halted(tx *sql.Tx, ticket string) (*halt, error) {
	var h halt
	err := tx.QueryRow(`SELECT assignment,decision,reviewed FROM (
 SELECT d.assignment,p.decision,p.reviewed,row_number() OVER (PARTITION BY d.assignment ORDER BY p.rowid DESC) AS n
  FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source
 UNION ALL SELECT assignment,decision,reviewed,row_number() OVER (PARTITION BY assignment
  ORDER BY ref IN (SELECT review FROM `+currentOffer+` JOIN design_state USING(revision)) DESC,rowid DESC) FROM design_reviews)
 WHERE n=1 AND decision IN ('hold','return') AND assignment IN `+designsOf(ticketOutputs)+` LIMIT 1`, ticket).Scan(&h.design, &h.decision, &h.since)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &h, err
}

// anew gives a notice another name for each hold or return of its design since
// it was first told, so that it is told again after the release. Without one
// the name stays, also that of a notice from an earlier build.
func anew(q queryer, about, outputs, of string) (string, error) {
	var holds int
	err := q.QueryRow(`SELECT count(*) FROM `+designDecisions+`
 WHERE decision IN ('hold','return') AND assignment IN `+designsOf(outputs)+`
 AND julianday(reviewed)>=(SELECT min(julianday(sent)) FROM messages WHERE about=?2)`, of, about).Scan(&holds)
	if holds != 0 {
		about += fmt.Sprintf(" hold %d", holds)
	}
	return about, err
}

// Anew is the name of a notice about a ticket, a new one after a hold.
func (s *Store) Anew(about, ticket string) (string, error) {
	return anew(s.db, about, ticketOutputs, ticket)
}

func mayGoOn(tx *sql.Tx, ticket string) error {
	h, err := halted(tx, ticket)
	if err == nil && h != nil {
		err = fmt.Errorf("%w; ticket %s goes on after the next release of %s", ErrHalted, ticket, h.design)
	}
	return err
}

func isWithdrawn(q queryer, ticket string) (is bool, err error) {
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM withdrawn WHERE ticket=?)`, ticket).Scan(&is)
	return is, err
}
