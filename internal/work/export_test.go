package work

import "errors"

// TicketPlanner is the answer that permission, messages and requests ask for.
func (s *Store) TicketPlanner(ticket string) (string, error) { return ticketPlanner(s.db, ticket) }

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
