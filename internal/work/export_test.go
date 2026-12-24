package work

// TicketPlanner is the answer that permission, messages and requests ask for.
func (s *Store) TicketPlanner(ticket string) (string, error) { return ticketPlanner(s.db, ticket) }
