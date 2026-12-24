package execution

import (
	"errors"

	"gui2/internal/project"
	"gui2/internal/work"
)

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

// tellFailures tells of each failed long test once.
func (w *watcher) tellFailures() (problem error) {
	failed, err := w.s.UntoldFailures()
	if err != nil || len(failed) == 0 {
		return err
	}
	m, err := w.Merger(w.Project)
	if err != nil {
		return err
	}
	for _, t := range failed {
		passed, err := w.s.PassBefore(t)
		var last string
		var merges []string
		if err == nil && passed != nil {
			last = passed.Version
			merges, err = m.Between(last, t.Version)
		}
		if err == nil {
			err = w.tellTestEngineer(w.s, t.About(), longFailed(t, last, merges))
		}
		problem = errors.Join(problem, err)
	}
	return problem
}

// slow is what is to be told about the time that merges take, if anything is.
func (set Settings) slow(p project.Project, s *work.Store) (about, text string, err error) {
	m, err := set.Merger(p)
	if err != nil {
		return "", "", err
	}
	budget, err := m.Budget()
	if err != nil {
		return "", "", err
	}
	about, middle, err := s.Slow(budget)
	return about, overBudget(middle, budget), err
}

func (w *watcher) tellSlow() error {
	about, text, err := w.slow(w.Project, w.s)
	if about == "" || err != nil {
		return err
	}
	return w.tellTestEngineer(w.s, about, text)
}
