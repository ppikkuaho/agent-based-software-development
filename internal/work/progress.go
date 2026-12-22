package work

import (
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// StageEvidence keeps implementation, landing and ticket acceptance separate.
// This query makes no judgment about the capability or its stage dependencies.
type StageEvidence struct {
	Release         Release
	Current         bool
	Tickets         []TicketEvidence
	Acceptance      *Acceptance      `json:",omitempty"`
	PostAcceptance  []TicketEvidence `json:",omitempty"`
	RequiredReviews []string         `json:",omitempty"`
}

type TicketEvidence struct {
	Order              Order
	Attempts           []AttemptEvidence
	CompletionEvidence string `json:",omitempty"`
}

type AttemptEvidence struct {
	Number      int
	Started     string
	SessionID   string       `json:",omitempty"`
	Submission  *Receipt     `json:",omitempty"`
	Observation *Observation `json:",omitempty"`
	Cause       string       `json:",omitempty"`
}

// Stage reads one consistent revision, including attempts no longer visible
// in the outstanding-work inventory. Counts alone cannot establish acceptance.
func Stage(p project.Project, stage, revision string) (StageEvidence, error) {
	var view StageEvidence
	dir, err := p.ExistingOperations()
	if err != nil {
		return view, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return view, err
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	view.Release = Release{Stage: stage, Revision: revision}
	err = tx.QueryRow(`SELECT review,previous FROM releases WHERE stage=? AND revision=?`, stage, revision).Scan(&view.Release.Review, &view.Release.Previous)
	if errors.Is(err, sql.ErrNoRows) {
		return view, ErrStale
	}
	if err != nil {
		return view, err
	}
	err = current(tx, stage, revision)
	if err != nil && !errors.Is(err, ErrStale) {
		return view, err
	}
	view.Current = err == nil
	// Reading an older project must not create tables. Review duties share
	// one acceptance identity and are not an execution or completion claim.
	tables, err := existingTables(tx)
	if err != nil {
		return view, err
	}
	if tables["acceptances"] {
		view.Acceptance, err = acceptance(tx, StageRef{stage, revision})
		if err != nil {
			return view, err
		}
		if view.Acceptance != nil {
			view.RequiredReviews = []string{"functional-qa", "code-review"}
		}
	}
	// A pre-queue submission has no landing evidence. Do not invent a
	// publication or require a writable upgrade to read its original receipt.
	fields, join := "NULL,NULL", ""
	if tables["landings"] {
		fields, join = "l.observation,l.cause", "LEFT JOIN landings l USING(ticket,attempt)"
	}
	rows, err := tx.Query(`SELECT t.ticket,t.details,t.completed,a.attempt,a.started,x.session,`+fields+`
	 FROM tickets t LEFT JOIN attempts a USING(ticket)
	 LEFT JOIN targets x USING(ticket,attempt) `+join+`
	 WHERE t.stage=? AND t.revision=? ORDER BY t.ticket,a.attempt`, stage, revision)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	var ticket *TicketEvidence
	for rows.Next() {
		var id, details string
		var completion, started, session, observation, cause sql.NullString
		var number sql.NullInt64
		if err = rows.Scan(&id, &details, &completion, &number, &started, &session, &observation, &cause); err != nil {
			return view, err
		}
		if ticket == nil || ticket.Order.Ticket != id {
			evidence := TicketEvidence{CompletionEvidence: completion.String}
			if err = json.Unmarshal([]byte(details), &evidence.Order); err != nil {
				return view, err
			}
			group := &view.Tickets
			if evidence.Order.PostAcceptance != nil {
				group = &view.PostAcceptance
			}
			*group = append(*group, evidence)
			ticket = &(*group)[len(*group)-1]
		}
		if !number.Valid {
			continue
		}
		a := AttemptEvidence{Number: int(number.Int64), Started: started.String, SessionID: session.String, Cause: cause.String}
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
