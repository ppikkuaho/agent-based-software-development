package work

import (
	"database/sql"

	"gui2/internal/project"
)

// Outstanding is a read of the latest attempt of each unfinished ticket,
// never another mutable board. A missing target means a start is uncertain.
type Outstanding struct {
	WaitingFor int64 `json:",omitempty"` // the message whose answer it needs
	Attempt
	Started string
	Target  *Target `json:",omitempty"`
}

// ProjectState is shared by durable inspection and live recovery. Only
// launches and ticket attempts need enrichment from the running processes.
type ProjectState struct {
	FindingDecisions   []FindingStatus     `json:",omitempty"`
	Reviews            []ReviewStatus      `json:",omitempty"`
	Details            []DetailReceipt     `json:",omitempty"`
	PlannerAssignments []PlannerAssignment `json:",omitempty"`
	DesignRevisions    []DesignRevision    `json:",omitempty"`
	ReleasedPlanning   []PlanningHandoff   `json:",omitempty"`
	HeldPlanning       []PlanningHandoff   `json:",omitempty"`
	Proposals          []ProposalPair      `json:",omitempty"`
	Architecture       *ArchitectureView   `json:",omitempty"`
	Entry              *Entry              `json:",omitempty"`
	AssignmentChanges  []AssignmentChange  `json:",omitempty"`
	AssignmentInForce  string              `json:",omitempty"`
	Paused             bool
	Slots              *int // how many implementers may work at once, null until it is set
}

type Inventory struct {
	ProjectState
	Launches []Launch `json:",omitempty"`
	Attempts []Outstanding
}

// Inspect also answers before the first production operation.
func Inspect(p project.Project) (Inventory, error) {
	return asked(p, (*Store).Inspect)
}

func (s *Store) Inspect() (Inventory, error) {
	var inv Inventory
	tx, err := s.db.Begin()
	if err != nil {
		return inv, err
	}
	defer tx.Rollback()
	if inv.Entry, err = entry(tx, s.project.Manager); err != nil {
		return inv, err
	}
	if inv.Entry != nil {
		inv.AssignmentChanges, err = assignmentChanges(tx, 0)
		if err != nil {
			return inv, err
		}
		inv.AssignmentInForce = inv.Entry.inForce(inv.AssignmentChanges)
		inv.FindingDecisions, err = findingDecisions(tx)
		if err != nil {
			return inv, err
		}
		inv.Reviews, err = reviewJobs(tx)
		if err != nil {
			return inv, err
		}
		if err = tx.QueryRow(`SELECT (SELECT slots FROM production_allowance)`).Scan(&inv.Slots); err != nil {
			return inv, err
		}
		inv.Details, err = details(tx)
		if err != nil {
			return inv, err
		}
		inv.DesignRevisions, err = designRevisions(tx)
		if err != nil {
			return inv, err
		}
		inv.Proposals, err = proposalPairs(tx)
		if err != nil {
			return inv, err
		}
		revision, err := currentArchitecture(tx)
		if err != nil {
			return inv, err
		}
		if revision != "" {
			v, err := architecture(tx, revision)
			if err != nil {
				return inv, err
			}
			inv.Architecture = &v
			inv.PlannerAssignments, err = plannerAssignments(tx, v)
			if err == nil {
				err = sharedImpact(tx, inv.PlannerAssignments)
			}
			if err != nil {
				return inv, err
			}
			handoffs, err := planningHandoffs(tx, v)
			if err != nil {
				return inv, err
			}
			for _, h := range handoffs {
				if !h.NeedsImpactReview && h.PlanningReview != nil && h.PlanningReview.Decision == "release" {
					inv.ReleasedPlanning = append(inv.ReleasedPlanning, h)
				} else {
					inv.HeldPlanning = append(inv.HeldPlanning, h)
				}
			}
		}
		inv.Launches, err = launches(tx)
		if err != nil {
			return inv, err
		}
	}
	if err = tx.QueryRow(`SELECT paused FROM project_control`).Scan(&inv.Paused); err != nil {
		return inv, err
	}
	inv.Attempts, err = unfinished(tx, "")
	return inv, err
}

// unfinished reads the latest attempt of each ticket that is not complete.
func unfinished(tx *sql.Tx, only string) ([]Outstanding, error) {
	rows, err := tx.Query(`SELECT a.ticket,a.attempt,a.started,t.root,t.base,t.home,t.session
	FROM attempts a JOIN tickets USING(ticket) LEFT JOIN targets t USING(ticket,attempt)
	WHERE completed IS NULL AND a.attempt=(SELECT MAX(attempt) FROM attempts WHERE ticket=a.ticket) AND ` + notTaken + only + ` ORDER BY a.ticket`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Outstanding
	for rows.Next() {
		var item Outstanding
		var root, base, home, id sql.NullString
		if err = rows.Scan(&item.Ticket, &item.Number, &item.Started, &root, &base, &home, &id); err != nil {
			return nil, err
		}
		if root.Valid {
			item.Target = &Target{Attempt: item.Attempt, Root: root.String, Base: base.String, Session: project.Session{Home: home.String, ID: id.String}}
		}
		if item.WaitingFor, err = waiting(tx, item.Attempt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
