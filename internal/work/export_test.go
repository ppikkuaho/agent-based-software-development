package work

import (
	"errors"
	"testing"
)

// TicketPlanner is the answer that permission, messages and requests ask for.
func (s *Store) TicketPlanner(ticket string) (job string, err error) {
	err = s.db.QueryRow(`SELECT `+plannerOf("?1"), ticket).Scan(&job)
	return job, err
}

// Demand is the request to the only planner of a project, or nil.
func (s *Store) Demand(have Supply) (*Demand, error) {
	due, err := s.Demands(have)
	if err != nil || len(due) == 0 {
		return nil, err
	}
	if len(due) > 1 {
		return nil, errors.New("more than one planner is asked")
	}
	return &due[0], nil
}

// ForgetWhoOrdered makes the order one that a build recorded which did not say by whom.
func (s *Store) ForgetWhoOrdered(t *testing.T, ticket string) {
	if _, err := s.db.Exec(`UPDATE ticket_details SET author_home='',author='' WHERE ticket=?`, ticket); err != nil {
		t.Fatal(err)
	}
}

// Returned is what Assign asks before it gives designs back to their designers.
func (s *Store) Returned() (decisions []string, err error) {
	tx, err := s.asking()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	due, err := designsDue(tx)
	for _, d := range due {
		if d.returned {
			decisions = append(decisions, d.decision)
		}
	}
	return decisions, err
}

// StageProgress asks for one stage. Everybody else asks for all.
func (s *Store) StageProgress(ref StageRef) (StageProgress, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return StageProgress{}, err
	}
	defer tx.Rollback()
	reviews, findings, err := s.reviewed(tx)
	if err != nil {
		return StageProgress{}, err
	}
	p, err := s.stageProgress(tx, ref, reviews, findings)
	if err == nil && p.Tickets == 0 {
		err = ErrStale
	}
	return p, err
}
