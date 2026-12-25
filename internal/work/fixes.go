package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gui2/internal/project"
)

// A straightforward post-merge fix gets a fresh ticket, not another
// attempt on the published ticket. Scope and closure come from the finding.
type FixRequest struct {
	Decision, Ticket, Title, Goal, Size, Boundaries, Sources, Verification string
	Effort, Model                                                          string
	Also                                                                   []int    // further findings of the same report that it corrects
	Files                                                                  []string // what the implementer has in full from the start
}

const fixSchema = `
CREATE TABLE IF NOT EXISTS finding_fixes (
 decision TEXT PRIMARY KEY NOT NULL REFERENCES finding_decisions(revision),
 ticket TEXT NOT NULL UNIQUE REFERENCES tickets(ticket), ordered TEXT NOT NULL
);
CREATE TEMP VIEW IF NOT EXISTS fix_authority AS
 SELECT f.ticket,t.revision FROM finding_fixes f JOIN tickets t USING(ticket);`

// corrections have each finding that an order corrects, the one it was ordered
// for and those in Also, without the orders that were withdrawn or superseded.
const corrections = `(SELECT f.decision,f.ticket,d.report,n.value AS number FROM finding_fixes f JOIN finding_decisions d ON d.revision=f.decision JOIN tickets t USING(ticket),
 (SELECT 0 AS main UNION ALL SELECT 1) m, json_each(iif(m.main,json_array(d.number),coalesce(json_extract(t.details,'$.PostAcceptance.Also'),json_extract(t.details,'$.BeforeAcceptance.Also'),'[]'))) n
 WHERE f.ticket NOT IN (SELECT ticket FROM withdrawn) AND f.ticket NOT IN ` + superseded + `)`

func (s *Store) IssueFix(actor project.Session, req FixRequest) (Order, error) {
	if err := s.CheckCoordinator(actor); err != nil {
		return Order{}, err
	}
	if !completeRefs(req.Decision, req.Ticket, req.Title, req.Goal, req.Boundaries, req.Sources, req.Verification) {
		return Order{}, errors.New("complete corrective order required")
	}
	_, model := s.CheckModel(req.Model, req.Effort, false)
	if err := errors.Join(checkEffort(req.Effort), model, checkFiles(req.Files)); err != nil {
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
	sources := req.Sources + "\n" + finding.Condition + "\n" + finding.Evidence + "\n" + finding.Consequence
	from := []string{finding.FromTicket}
	for i, n := range req.Also {
		_, other, err := s.finding(FindingRef{d.Report, n})
		if err != nil {
			return Order{}, fmt.Errorf("finding %d in Also: the report has %d findings", n, len(report.Findings))
		}
		if n == d.Number || slices.Contains(req.Also[:i], n) {
			return Order{}, fmt.Errorf("Also names finding %d, which the order corrects already", n)
		}
		sources += "\n" + other.Condition + "\n" + other.Evidence + "\n" + other.Consequence
		from = append(from, other.FromTicket)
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
		order = Order{Effort: req.Effort, Model: req.Model, Files: req.Files, Ticket: req.Ticket, Stage: report.Stage, Revision: report.Revision, Title: req.Title, Goal: req.Goal, Size: req.Size, Boundaries: req.Boundaries,
			Sources: sources, Acceptance: d.ClosingCondition, Verification: req.Verification,
			PostAcceptance: &Correction{Finding: fmt.Sprintf("%s#%d", d.Report, d.Number), Reviewer: reviewer, ClosingCondition: d.ClosingCondition, Also: req.Also}}
		// Keep the original kind of order and its mark on replay, even after acceptance.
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
			if order.Sensitive, err = sensitive(tx, from); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			var recorded Order
			if err = json.Unmarshal([]byte(previous), &recorded); err != nil {
				return err
			}
			order.Sensitive = recorded.Sensitive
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
		latest, err := latestDecision(tx, d.FindingRef)
		if err != nil {
			return err
		}
		if latest.Revision != req.Decision {
			return fmt.Errorf("this decision was replaced. The latest decision on this finding is %q: %s. A correction can be ordered only from the latest, and only if that is correct", latest.Revision, latest.Disposition)
		}
		var taken bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tickets WHERE ticket=?1) OR EXISTS(SELECT 1 FROM plan_tickets WHERE ticket=?1) OR EXISTS(SELECT 1 FROM ticket_details WHERE ticket=?1)`, req.Ticket).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrOwned
		}
		for _, n := range req.Also {
			// It is over with its recheck, or once merged if nobody will recheck it.
			var under string
			err = tx.QueryRow(`SELECT ticket FROM `+corrections+` c WHERE report=? AND number=? AND decision NOT IN (SELECT decision FROM finding_rechecks)
 AND NOT (ticket IN (SELECT ticket FROM completions) AND EXISTS(SELECT 1 FROM finding_decisions WHERE previous=c.decision)) LIMIT 1`, d.Report, n).Scan(&under)
			if err == nil {
				return fmt.Errorf("a correction of finding %d in Also is already under way: ticket %s", n, under)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if _, err = tx.Exec(`INSERT INTO tickets(ticket,stage,revision,details) VALUES(?,?,?,?)`, req.Ticket, stageKey(report.StageRef), report.Revision, string(data)); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO finding_fixes(decision,ticket,ordered) VALUES(?,?,?)`, req.Decision, req.Ticket, now()); err != nil {
			return err
		}
		for _, n := range req.Also {
			other := FindingDecision{FindingRef: FindingRef{d.Report, n}, Disposition: "close", Reason: fmt.Sprintf("Corrected together with finding %d in ticket %s.", d.Number, req.Ticket)}
			latest, err := latestDecision(tx, other.FindingRef)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			other.Previous = latest.Revision
			ref, err := s.retainDecision(actor, other)
			if err != nil {
				return err
			}
			if _, err = recordDecision(tx, actor, ref, other); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Order{}, err
	}
	return order, nil
}

// sensitive is the mark of a correction of faults from these tickets: yes if one
// of them is, no only if all are known not to be, otherwise nil. "" is unknown.
func sensitive(tx *sql.Tx, from []string) (*bool, error) {
	yes, known := false, true
	for _, ticket := range from {
		var mark *bool
		if ticket != "" { // It has started, so its order stays as it is.
			if err := tx.QueryRow(`SELECT json_extract(details,'$.Sensitive') FROM tickets WHERE ticket=?`, ticket).Scan(&mark); err != nil {
				return nil, err
			}
		}
		known = known && mark != nil
		yes = yes || mark != nil && *mark
	}
	if !yes && !known {
		return nil, nil
	}
	return &yes, nil
}
