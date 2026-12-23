package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"gui2/internal/project"
)

// A straightforward post-merge fix gets a fresh ticket, not another
// attempt on the published ticket. Scope and closure come from the finding.
type FixRequest struct {
	Decision, Ticket, Title, Goal, Size, Boundaries, Sources, Verification string
	Effort                                                                 string
}

const fixSchema = `
CREATE TABLE IF NOT EXISTS finding_fixes (
 decision TEXT PRIMARY KEY NOT NULL REFERENCES finding_decisions(revision),
 ticket TEXT NOT NULL UNIQUE REFERENCES tickets(ticket), ordered TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS fix_impacts (
 decision TEXT NOT NULL REFERENCES finding_fixes(decision),
 ref TEXT NOT NULL REFERENCES claim_reviews(ref), PRIMARY KEY(decision,ref)
);
-- A fresh review can cover an existing fix, never the older acceptance.
CREATE VIEW IF NOT EXISTS fix_authority AS
 SELECT f.ticket,f.decision,t.revision,coalesce(c.review,r.review) AS review,c.ref AS impact
 FROM finding_fixes f JOIN tickets t USING(ticket) JOIN releases r USING(stage,revision)
 LEFT JOIN claim_reviews c ON c.ref=(SELECT ref FROM fix_impacts i WHERE i.decision=f.decision ORDER BY i.rowid DESC LIMIT 1);`

// A superseded decision remains readable and its receipt replayable,
// but cannot issue work or let an old, unstarted order into production.
func currentFix(tx *sql.Tx, decision string) error {
	var superseded bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_decisions WHERE previous=?)`, decision).Scan(&superseded); err != nil {
		return err
	}
	if superseded {
		return ErrStale
	}
	return nil
}

// A requested review already has evidence of stage work on the published
// line. It needs a current release, not approval of the defect it found.
func correctionAuthority(tx *sql.Tx, report ReviewReport) error {
	if report.Accepted != "" {
		_, err := acceptedStage(tx, report.StageRef)
		return err
	}
	if _, err := reviewRequest(tx, report.ReviewJob); err != nil {
		return err
	}
	release, err := normalReview(tx, report.StageRef)
	if err != nil {
		return err
	}
	return currentNormalReview(tx, report.Revision, release)
}

func (s *Store) IssueFix(actor project.Session, req FixRequest) (Order, error) {
	if err := s.CheckCoordinator(actor); err != nil {
		return Order{}, err
	}
	if !completeRefs(req.Decision, req.Ticket, req.Title, req.Goal, req.Boundaries, req.Sources, req.Verification) {
		return Order{}, errors.New("complete corrective order required")
	}
	if err := checkEffort(req.Effort); err != nil {
		return Order{}, err
	}
	raw, err := s.project.Revision(req.Decision)
	if err != nil {
		return Order{}, err
	}
	var d FindingDecision
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return Order{}, err
	}
	if d.Disposition != "correct" || !completeRefs(d.ClosingCondition) {
		return Order{}, ErrAuthority
	}
	report, finding, err := s.finding(d.FindingRef)
	if err != nil {
		return Order{}, err
	}
	var order Order
	err = s.change(func(tx *sql.Tx) error {
		if err := coordinator(tx, actor); err != nil {
			return err
		}
		var reviewer string
		err := tx.QueryRow(`SELECT l.session FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
   JOIN initial_launches l ON l.evidence=r.launch WHERE d.revision=? AND d.report=? AND d.number=?
   AND d.disposition='correct' AND r.job=?`, req.Decision, d.Report, d.Number, report.Job).Scan(&reviewer)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAuthority
		}
		if err != nil {
			return err
		}
		order = Order{Effort: req.Effort, Ticket: req.Ticket, Stage: report.Stage, Revision: report.Revision, Title: req.Title, Goal: req.Goal, Size: req.Size, Boundaries: req.Boundaries,
			Sources: req.Sources + "\n" + finding.Condition + "\n" + finding.Evidence + "\n" + finding.Consequence, Acceptance: d.ClosingCondition, Verification: req.Verification,
			PostAcceptance: &Correction{Finding: fmt.Sprintf("%s#%d", d.Report, d.Number), Reviewer: reviewer, ClosingCondition: d.ClosingCondition}}
		// Keep the original kind of order on replay, even after acceptance.
		var previous string
		var early bool
		err = tx.QueryRow(`SELECT t.details,json_type(t.details,'$.BeforeAcceptance') IS NOT NULL
 FROM finding_fixes f JOIN tickets t USING(ticket) WHERE f.decision=?`, req.Decision).Scan(&previous, &early)
		replay := err == nil
		if errors.Is(err, sql.ErrNoRows) {
			accepted, err := acceptance(tx, StageRef{stageKey(report.StageRef), report.Revision})
			if err != nil {
				return err
			}
			early = accepted == nil
		} else if err != nil {
			return err
		}
		if early {
			order.BeforeAcceptance, order.PostAcceptance = order.PostAcceptance, nil
		}
		data, err := json.Marshal(order)
		if err != nil {
			return err
		}
		if replay {
			if previous != string(data) {
				return ErrChanged
			}
			return nil
		}
		if err = currentFix(tx, req.Decision); err != nil {
			return err
		}
		if _, err = productionRoom(tx); err != nil {
			return err
		}
		if err = correctionAuthority(tx, report); err != nil {
			return err
		}
		var taken bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=?) OR EXISTS(SELECT 1 FROM plan_tickets WHERE ticket=?)`, req.Ticket, req.Ticket).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrOwned
		}
		if _, err = tx.Exec(`INSERT INTO tickets(ticket,stage,revision,details) VALUES(?,?,?,?)`, req.Ticket, stageKey(report.StageRef), report.Revision, string(data)); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO finding_fixes(decision,ticket,ordered) VALUES(?,?,?)`, req.Decision, req.Ticket, now())
		return err
	})
	if err != nil {
		return Order{}, err
	}
	return order, nil
}
