package work

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"gui2/internal/project"
)

// Outstanding is a read of the latest attempt of each unfinished ticket,
// never another mutable board. A missing target means a start is uncertain.
type Outstanding struct {
	WaitingFor  string   `json:",omitempty"`
	Unconfirmed []string `json:",omitempty"`
	Attempt
	Started     string
	Target      *Target      `json:",omitempty"`
	Receipt     *Receipt     `json:",omitempty"`
	Stream      string       `json:",omitempty"`
	Observation *Observation `json:",omitempty"`
}

// ProjectState is shared by durable inspection and live recovery. Only
// launches and ticket attempts need enrichment from the running processes.
type ProjectState struct {
	Turns              []Turn              `json:",omitempty"`
	FindingDecisions   []FindingStatus     `json:",omitempty"`
	Reviews            []ReviewStatus      `json:",omitempty"`
	ProductionSlots    *int                `json:",omitempty"`
	Details            []DetailReceipt     `json:",omitempty"`
	PlannerAssignments []PlannerAssignment `json:",omitempty"`
	DesignRevisions    []DesignRevision    `json:",omitempty"`
	ReleasedPlanning   []PlanningHandoff   `json:",omitempty"`
	HeldPlanning       []PlanningHandoff   `json:",omitempty"`
	Proposals          []ProposalPair      `json:",omitempty"`
	Architecture       *ArchitectureView   `json:",omitempty"`
	Entry              *Entry              `json:",omitempty"` // Separate from prepared-delivery authority below.
	Authorized, Paused bool
	Slots              *int
}

type Inventory struct {
	ProjectState
	Launches []Launch `json:",omitempty"`
	Attempts []Outstanding
}

// Inspect must also work before the first production operation. It never
// creates authority, repairs a missing target, or reissues an external call.
func Inspect(p project.Project) (Inventory, error) {
	var inv Inventory
	dir, err := p.ExistingOperations()
	if err == nil {
		_, err = os.Stat(filepath.Join(dir, "work.sqlite"))
	}
	if errors.Is(err, os.ErrNotExist) {
		return inv, nil
	}
	if err != nil {
		return inv, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return inv, err
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return inv, err
	}
	defer tx.Rollback()
	tables, err := existingTables(tx)
	if err != nil {
		return inv, err
	}
	if tables["production_entry"] {
		inv.Entry, err = entry(tx, p.Manager)
		if err != nil {
			return inv, err
		}
	}
	if inv.Entry != nil {
		if tables["finding_decisions"] {
			inv.FindingDecisions, err = findingDecisions(tx)
			if err != nil {
				return inv, err
			}
		}
		if tables["normal_coverage"] {
			inv.Reviews, err = reviewJobs(tx, tables["review_reports"], tables["code_requests"])
			if err != nil {
				return inv, err
			}
		}
		if tables["production_allowance"] {
			if err = tx.QueryRow(`SELECT (SELECT slots FROM production_allowance)`).Scan(&inv.ProductionSlots); err != nil {
				return inv, err
			}
		}
		if tables["ticket_details"] {
			inv.Details, err = details(tx)
			if err != nil {
				return inv, err
			}
		}
		if tables["design_returns"] {
			inv.DesignRevisions, err = designRevisions(tx)
			if err != nil {
				return inv, err
			}
		}
		if tables["interface_comparisons"] {
			inv.Proposals, err = proposalPairs(tx)
			if err != nil {
				return inv, err
			}
		}
		if tables["architecture_offers"] {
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
				if tables["planner_assignments"] {
					inv.PlannerAssignments, err = plannerAssignments(tx, v, tables)
					if err == nil && tables["shared_coverage"] {
						err = sharedImpact(tx, inv.PlannerAssignments)
					}
					if err != nil {
						return inv, err
					}
				}
				handoffs, err := planningHandoffs(tx, v, tables["planning_reviews"])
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
		}
		if tables["role_turns"] {
			inv.Turns, err = turns(tx)
			if err != nil {
				return inv, err
			}
		}
		if tables["initial_launches"] {
			inv.Launches, err = launches(tx)
			if err != nil {
				return inv, err
			}
		}
	}
	if tables["project_control"] {
		err = tx.QueryRow(`SELECT project_control.paused,slots FROM project_control LEFT JOIN authority USING(singleton)`).Scan(&inv.Paused, &inv.Slots)
	} else {
		err = tx.QueryRow(`SELECT paused,slots FROM authority`).Scan(&inv.Paused, &inv.Slots)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return inv, nil
	}
	if err != nil {
		return inv, err
	}
	inv.Authorized = inv.Slots != nil
	// Inspection may precede the first writable open after an upgrade. Do
	// not migrate an old database just to find its outstanding submission.
	rows, err := tx.Query(`SELECT a.ticket,a.attempt,a.started,t.root,t.base,t.home,t.session
	FROM attempts a JOIN tickets USING(ticket) LEFT JOIN targets t USING(ticket,attempt)
	WHERE completed IS NULL AND a.attempt=(SELECT MAX(attempt) FROM attempts WHERE ticket=a.ticket) ORDER BY a.ticket`)
	if err != nil {
		return inv, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Outstanding
		var root, base, home, id sql.NullString
		if err = rows.Scan(&item.Ticket, &item.Number, &item.Started, &root, &base, &home, &id); err != nil {
			return inv, err
		}
		if root.Valid {
			item.Target = &Target{Attempt: item.Attempt, Root: root.String, Base: base.String, Session: project.Session{Home: home.String, ID: id.String}}
		}
		item.Receipt, err = receipt(tx, item.Attempt)
		if err != nil {
			return inv, err
		}
		if item.Receipt != nil && tables["landings"] {
			l, e := landing(tx, item.Attempt)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return inv, e
			}
			item.Stream, item.Observation = l.Stream, l.Observation
		}
		if tables["questions"] {
			pending, e := waiting(tx, item.Attempt)
			if e != nil {
				return inv, e
			}
			if pending != nil {
				item.WaitingFor = pending.Key
			}
			unconfirmed, e := tx.Query(`SELECT key FROM questions WHERE ticket=? AND attempt=? AND issued IS NOT NULL AND delivered IS NULL`, item.Ticket, item.Number)
			if e != nil {
				return inv, e
			}
			for unconfirmed.Next() {
				var key string
				if e = unconfirmed.Scan(&key); e != nil {
					unconfirmed.Close()
					return inv, e
				}
				item.Unconfirmed = append(item.Unconfirmed, key)
			}
			if e = unconfirmed.Close(); e != nil {
				return inv, e
			}
		}
		inv.Attempts = append(inv.Attempts, item)
	}
	return inv, rows.Err()
}

func existingTables(tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := make(map[string]bool)
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		tables[name] = true
	}
	return tables, rows.Err()
}
