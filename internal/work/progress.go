package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"gui2/internal/project"
)

// StageEvidence keeps implementation, landing and ticket acceptance separate.
// This query makes no judgment about the capability or its stage dependencies.
type StageEvidence struct {
	PrerequisiteReview string         `json:",omitempty"`
	ImpactReview       string         `json:",omitempty"`
	Prerequisites      []StageVersion `json:",omitempty"`
	Unassigned         []string       `json:",omitempty"`
	Release            Release
	Current            bool
	Tickets            []TicketEvidence
	Acceptance         *Acceptance      `json:",omitempty"`
	PostAcceptance     []TicketEvidence `json:",omitempty"`
	RequiredReviews    []string         `json:",omitempty"`
}

type TicketEvidence struct {
	FixImpactReview    string `json:",omitempty"`
	Order              Order
	Attempts           []AttemptEvidence
	CompletionEvidence string `json:",omitempty"`
	CompletedBy        string `json:",omitempty"`
	CompletedAt        string `json:",omitempty"`
}

type AttemptEvidence struct {
	Investigator string `json:",omitempty"`
	Investigated string `json:",omitempty"`
	Number       int
	Started      string
	SessionID    string       `json:",omitempty"`
	Submission   *Receipt     `json:",omitempty"`
	Observation  *Observation `json:",omitempty"`
	Cause        string       `json:",omitempty"`
}

// Stage reads one consistent revision, including attempts no longer visible
// in the outstanding-work inventory. Counts alone cannot establish acceptance.
func Stage(p project.Project, stage, revision string) (StageEvidence, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return StageEvidence{}, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return StageEvidence{}, err
	}
	defer s.Close()
	return s.Stage(stage, revision)
}

func (s *Store) Stage(stage, revision string) (StageEvidence, error) {
	var view StageEvidence
	tx, err := s.db.Begin()
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	// A single planned ticket may deliver multiple independently assessed
	// capabilities. Resolve the visible pair without exposing its storage key.
	tables, err := existingTables(tx)
	if err != nil {
		return view, err
	}
	view.Release = Release{Stage: stage, Revision: revision}
	key := stage
	normal := false
	if tables["normal_coverage"] {
		err = tx.QueryRow(`SELECT release_key FROM normal_coverage WHERE stage=? AND revision=?`, stage, revision).Scan(&key)
		if err == nil {
			normal = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return view, err
		}
		if !normal {
			if err = preparedStage(tx, stage, revision); err != nil {
				return view, err
			}
		}
	}
	err = tx.QueryRow(`SELECT review,previous FROM releases WHERE stage=? AND revision=?`, key, revision).Scan(&view.Release.Review, &view.Release.Previous)
	if errors.Is(err, sql.ErrNoRows) {
		return view, ErrStale
	}
	if err != nil {
		return view, err
	}
	if normal {
		missing, e := tx.Query(`SELECT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 WHERE w.stage=? AND w.output=? AND NOT EXISTS(SELECT 1 FROM normal_coverage c WHERE c.ticket=w.ticket AND c.stage=w.stage AND c.revision=w.output) ORDER BY w.ticket`, stage, revision)
		if e != nil {
			return view, e
		}
		defer missing.Close()
		for missing.Next() {
			var ticket string
			if e = missing.Scan(&ticket); e != nil {
				return view, e
			}
			view.Unassigned = append(view.Unassigned, ticket)
		}
		if e = missing.Err(); e != nil {
			return view, e
		}
		if tables["claim_reviews"] {
			err = tx.QueryRow(`SELECT ref FROM claim_reviews, json_each(stages) st WHERE review=? AND st.value=?`, view.Release.Review, stage).Scan(&view.ImpactReview)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return view, err
			}
		}
		err = currentNormalReview(tx, revision, view.Release.Review)
	} else {
		err = current(tx, stage, revision)
	}
	if err != nil && !errors.Is(err, ErrStale) {
		return view, err
	}
	view.Current = err == nil
	if tables["acceptances"] {
		view.Acceptance, err = acceptance(tx, StageRef{key, revision})
		if err != nil {
			return view, err
		}
		if view.Acceptance != nil {
			if normal && tables["prerequisite_reviews"] {
				view.PrerequisiteReview, err = prerequisiteReview(tx, StageRef{stage, revision})
				if err != nil {
					return view, err
				}
			}
			view.Acceptance.Stage = stage
			view.RequiredReviews = requiredReviews()
		}
	}
	// A pre-queue submission has no landing evidence. Do not invent a
	// publication or require a writable upgrade to read its original receipt.
	fields, join := "NULL,NULL", ""
	if tables["landings"] {
		fields, join = "l.observation,l.cause", "LEFT JOIN landings l USING(ticket,attempt)"
	}
	if tables["investigations"] {
		fields += ",i.session,i.recorded"
		join += " LEFT JOIN investigations i USING(ticket,attempt)"
	} else {
		fields += ",NULL,NULL"
	}
	if tables["completions"] {
		fields += ",done.session,done.recorded"
		join += " LEFT JOIN completions done USING(ticket)"
	} else {
		fields += ",NULL,NULL"
	}
	rows, err := tx.Query(`SELECT t.ticket,t.details,t.completed,a.attempt,a.started,x.session,`+fields+`
	 FROM tickets t LEFT JOIN attempts a USING(ticket)
	 LEFT JOIN targets x USING(ticket,attempt) `+join+`
	 WHERE `+stageTickets(normal, tables["finding_fixes"])+` ORDER BY t.ticket,a.attempt`, stage, revision)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	var ticket *TicketEvidence
	for rows.Next() {
		var id, details string
		var completion, started, session, observation, cause, investigator, investigated, completedBy, completedAt sql.NullString
		var number sql.NullInt64
		if err = rows.Scan(&id, &details, &completion, &number, &started, &session, &observation, &cause, &investigator, &investigated, &completedBy, &completedAt); err != nil {
			return view, err
		}
		if ticket == nil || ticket.Order.Ticket != id {
			evidence := TicketEvidence{CompletionEvidence: completion.String, CompletedBy: completedBy.String, CompletedAt: completedAt.String}
			if err = json.Unmarshal([]byte(details), &evidence.Order); err != nil {
				return view, err
			}
			if normal && evidence.Order.Planned != nil {
				_, deps, e := stageObligations(evidence.Order, StageRef{stage, revision})
				if e != nil {
					return view, e
				}
				for _, dep := range deps {
					prior, e := acceptance(tx, StageRef{stageKey(dep), dep.Revision})
					if e != nil {
						return view, e
					}
					if prior != nil {
						v := StageVersion{dep, prior.IntegratedVersion}
						if !slices.Contains(view.Prerequisites, v) {
							view.Prerequisites = append(view.Prerequisites, v)
						}
					}
				}
			}
			group := &view.Tickets
			if evidence.Order.PostAcceptance != nil || evidence.Order.BeforeAcceptance != nil {
				if normal && tables["fix_impacts"] {
					if err = tx.QueryRow(`SELECT coalesce(impact,'') FROM fix_authority WHERE ticket=?`, id).Scan(&evidence.FixImpactReview); err != nil {
						return view, err
					}
				}
				if evidence.Order.PostAcceptance != nil {
					group = &view.PostAcceptance
				}
			}
			*group = append(*group, evidence)
			ticket = &(*group)[len(*group)-1]
		}
		if !number.Valid {
			continue
		}
		a := AttemptEvidence{Number: int(number.Int64), Started: started.String, SessionID: session.String, Cause: cause.String, Investigator: investigator.String, Investigated: investigated.String}
		if a.Submission, err = receipt(tx, Attempt{id, a.Number}); err != nil {
			return view, err
		}
		if observation.Valid {
			if err = json.Unmarshal([]byte(observation.String), &a.Observation); err != nil {
				return view, err
			}
		}
		ticket.Attempts = append(ticket.Attempts, a)
	}
	return view, rows.Err()
}
