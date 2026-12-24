package execution

import (
	"gui2/internal/project"
	"gui2/internal/work"
)

// testEngineer is the coordinator as long as there is no test engineer.
func (r Runner) testEngineer(s *work.Store) (project.Session, error) {
	if to, err := s.TestEngineer(); to != nil || err != nil {
		return *to, err
	}
	return r.coordinator(s)
}

// long starts the long tests that are due, unless a change is just on its way
// to main: they would miss it. left says that this version is not judged yet.
func (w *watcher) long() (left bool, err error) {
	m, err := w.Merger(w.Project)
	if err != nil {
		return false, err
	}
	due, left, err := m.LongDue(w.s)
	if err != nil || !due {
		return left, err
	}
	if next, err := w.s.NextMerge(); err != nil || next != nil {
		return left, err
	}
	return left, w.start("long", "", "long")
}

// LongFails tells the test engineer once for each version and reason why a round
// of long tests cannot run. No later look would find it.
func LongFails(p project.Project, s *work.Store) func(version string, reason error) error {
	return func(version string, reason error) error {
		to, err := Runner{Project: p}.testEngineer(s)
		if err == nil {
			_, err = tell(p, s, to, "unstarted long "+version+" "+reason.Error(), notStarted("The round of long tests on "+version, reason, p.Workspace))
		}
		return err
	}
}

// failure is the text about a failed long test.
func (r Runner) failure(s *work.Store, t work.Trial) (string, error) {
	passed, err := s.PassBefore(t)
	if err != nil || passed == nil {
		return longFailed(t, "", nil), err
	}
	m, err := r.Merger(r.Project)
	if err != nil {
		return "", err
	}
	merges, err := m.Between(passed.Version, t.Version)
	return longFailed(t, passed.Version, merges), err
}

// slow is what is to be told about the time that merges take, if anything is.
func (set Settings) slow(p project.Project, s *work.Store) (about, text string, err error) {
	m, err := set.Merger(p)
	if err != nil {
		return "", "", err
	}
	about, middle, budget, err := s.Slow(m.Budget)
	return about, overBudget(middle, budget), err
}
