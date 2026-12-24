package work

import "testing"

// TicketPlanner is the answer that permission, messages and requests ask for.
func (s *Store) TicketPlanner(ticket string) (string, error) { return ticketPlanner(s.db, ticket) }

// ForgetWhoOrdered makes the order one that a build recorded which did not say by whom.
func (s *Store) ForgetWhoOrdered(t *testing.T, ticket string) {
	if _, err := s.db.Exec(`UPDATE ticket_details SET author_home='',author='' WHERE ticket=?`, ticket); err != nil {
		t.Fatal(err)
	}
}
