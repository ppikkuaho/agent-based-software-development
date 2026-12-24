package execution

import "gui2/internal/work"

// tellTestEngineer reaches the coordinator as long as there is no test engineer.
func (r Runner) tellTestEngineer(s *work.Store, about, text string) error {
	to, err := s.TestEngineer()
	if err != nil {
		return err
	}
	if to == nil {
		return r.tellCoordinator(s, about, text)
	}
	_, err = tell(r.Project, s, *to, about, text)
	return err
}
