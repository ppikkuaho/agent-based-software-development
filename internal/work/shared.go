package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// A later design may name a ticket already planned under another design.
// This is coverage, not another implementation or a dependency edge.
type SharedCoverage struct {
	Stage, Ticket, Plan string
}

const sharedSchema = `
CREATE TABLE IF NOT EXISTS ticket_continuity (
 revision TEXT NOT NULL, ticket TEXT NOT NULL, basis TEXT NOT NULL,
 PRIMARY KEY(revision,ticket), FOREIGN KEY(revision,ticket) REFERENCES plan_tickets(revision,ticket),
 FOREIGN KEY(basis,ticket) REFERENCES plan_tickets(revision,ticket)
);
CREATE TEMP VIEW IF NOT EXISTS ticket_versions AS SELECT t.revision,t.ticket,coalesce(c.basis,t.revision) AS basis
 FROM plan_tickets t LEFT JOIN ticket_continuity c USING(revision,ticket);
CREATE TABLE IF NOT EXISTS shared_coverage (
 revision TEXT NOT NULL REFERENCES plans(revision), stage TEXT NOT NULL,
 ticket TEXT NOT NULL, owner_plan TEXT NOT NULL,
 PRIMARY KEY(revision,stage,ticket),
 FOREIGN KEY(owner_plan,ticket) REFERENCES plan_tickets(revision,ticket)
);
CREATE TEMP VIEW IF NOT EXISTS ticket_links AS SELECT revision,ticket,group_concat(stage||' '||owner_plan ORDER BY stage) AS links
 FROM shared_coverage GROUP BY revision,ticket;`

// A change elsewhere in a plan must not invalidate an unchanged ticket.
// Compare adjacent snapshots, so removing and later restoring a ticket
// does not revive earlier links. Read the prior document outside the tx.
func (s *Store) unchangedTickets(p ImplementationPlan) ([]string, error) {
	if p.Previous == "" {
		return nil, nil
	}
	raw, err := s.project.Revision(p.Previous)
	if err != nil {
		return nil, err
	}
	var old ImplementationPlan
	if err = json.Unmarshal([]byte(raw), &old); err != nil {
		return nil, err
	}
	if old.Job != p.Job {
		return nil, ErrStale
	}
	prior := map[string]PlannedTicket{}
	for _, item := range old.Tickets {
		prior[item.Ticket] = item
	}
	var ids []string
	for _, item := range p.Tickets {
		prev := prior[item.Ticket]
		if prev.Stage == item.Stage && prev.Title == item.Title && prev.Description == item.Description && prev.Size == item.Size && reflect.DeepEqual(prev.ExpectedLines, item.ExpectedLines) && slices.Equal(prev.Also, item.Also) && slices.Equal(prev.Requires, item.Requires) {
			ids = append(ids, item.Ticket)
		}
	}
	return ids, nil
}

// Check the actual referenced version before the short transaction. The
// manager has not released any other design just by releasing the borrower.
func (s *Store) sharedSources(p ImplementationPlan) (map[string]PlanningRequest, error) {
	sources := make(map[string]PlanningRequest)
	for _, link := range p.Shared {
		raw, err := s.project.Revision(link.Plan)
		if err != nil {
			return nil, err
		}
		var owner ImplementationPlan
		if err = json.Unmarshal([]byte(raw), &owner); err != nil {
			return nil, err
		}
		if owner.Job == p.Job || !slices.ContainsFunc(owner.Tickets, func(t PlannedTicket) bool { return t.Ticket == link.Ticket }) {
			return nil, ErrStale
		}
		if _, ok := sources[link.Plan]; !ok {
			if _, err = s.PlannerInput(owner.PlanningRequest); err != nil {
				return nil, err
			}
			sources[link.Plan] = owner.PlanningRequest
		}
	}
	return sources, nil
}

func recordSharing(tx *sql.Tx, revision string, links []SharedCoverage, sources map[string]PlanningRequest) error {
	for _, request := range sources {
		if err := checkCurrentPlanning(tx, request); err != nil {
			return err
		}
	}
	for _, link := range links {
		var current bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM ticket_versions linked JOIN plans p USING(revision)
 JOIN effective_plans current ON current.job=p.job
 JOIN ticket_versions cur ON cur.revision=current.revision AND cur.ticket=linked.ticket
 WHERE linked.revision=? AND linked.ticket=? AND linked.basis=cur.basis)`, link.Plan, link.Ticket).Scan(&current)
		if err != nil {
			return err
		}
		if !current {
			return ErrStale
		}
		if _, err := tx.Exec(`INSERT INTO shared_coverage(revision,stage,ticket,owner_plan) VALUES(?,?,?,?)`, revision, link.Stage, link.Ticket, link.Plan); err != nil {
			return err
		}
	}
	// An owner can revise the ticket, but cannot quietly remove the only
	// implementation of a still-current capability in another plan.
	var missing string
	err := tx.QueryRow(`SELECT s.ticket FROM shared_coverage s JOIN effective_plans USING(revision)
 WHERE NOT EXISTS(SELECT 1 FROM plan_tickets t JOIN effective_plans USING(revision) WHERE t.ticket=s.ticket)`).Scan(&missing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("shared implementation still required: %s", missing)
}

// A current plan that points at an earlier version of a ticket needs
// comparison again. A hold on either design also affects the shared work.
func sharedImpact(tx *sql.Tx, assignments []PlannerAssignment) error {
	byJob := map[string]*PlannerAssignment{}
	impacted := map[string]bool{}
	for i := range assignments {
		byJob[assignments[i].Job] = &assignments[i]
	}
	rows, err := tx.Query(`SELECT borrower.job,owner.job,linked.basis=cur.basis FROM shared_coverage s
 JOIN effective_plans borrower ON borrower.revision=s.revision
 JOIN ticket_versions linked ON linked.revision=s.owner_plan AND linked.ticket=s.ticket
 JOIN ticket_versions cur ON cur.ticket=s.ticket
 JOIN effective_plans owner ON owner.revision=cur.revision`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var borrower, owner string
		var same bool
		if err = rows.Scan(&borrower, &owner, &same); err != nil {
			return err
		}
		a, b := byJob[borrower], byJob[owner]
		if a == nil || b == nil || b.Plan == nil {
			return ErrChanged
		}
		if !same || a.NeedsImpactReview || b.NeedsImpactReview {
			impacted[borrower] = true
			impacted[owner] = true
		}
	}
	for job := range impacted {
		byJob[job].NeedsImpactReview = true
	}
	return rows.Err()
}
