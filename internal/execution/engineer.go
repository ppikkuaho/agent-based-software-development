package execution

import (
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/project"
	"gui2/internal/sessions"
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
	if next, err := w.s.InLine(); err != nil || next != nil {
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
			_, err = tell(p, s, to, "unstarted long "+version+" "+reason.Error(), notStarted("The round of long tests on "+version, reason))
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
	about, middle, budget, itself, err := s.Slow(m.Budget)
	return about, overBudget(middle, budget, itself), err
}

// back is a version that keeper.sh turned back, and to which build.
type back struct {
	work.Trial
	to, file string
}

// turnedBack lists those that this project put into use and nobody was told of.
func turnedBack(s *work.Store) (found []back, err error) {
	own, err := sessions.OwnFolder()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(own), "bad-*"))
	for _, file := range files {
		commit := strings.TrimPrefix(filepath.Base(file), "bad-")
		if commit == filepath.Base(own) {
			continue // The build turned back to tells it, not this one in its last seconds.
		}
		used, err := s.UntoldUse(commit)
		if err != nil {
			return found, err
		}
		if used != nil {
			found = append(found, back{*used, filepath.Base(own), file})
		}
	}
	return found, err
}

// newInUse lists the versions to tell the manager of, without those that were
// turned back, and the one in use now, which can be an earlier one. It waits
// while keeper.sh may still turn back the last one.
func newInUse(s *work.Store) (since string, versions []string, now string, err error) {
	own, err := sessions.OwnFolder()
	if err != nil {
		return "", nil, "", err
	}
	since, used, err := s.NewInUse()
	app := filepath.Dir(own)
	if _, sure := os.Stat(filepath.Join(app, "trying")); sure == nil {
		return since, nil, "", err
	}
	for _, t := range used {
		if _, good := os.Stat(filepath.Join(app, "bad-"+t.Version[:12])); good != nil {
			versions = append(versions, t.Version[:12])
		}
	}
	folder, gone := sessions.StartFolder(own)
	if gone != nil {
		return since, nil, "", gone
	}
	return since, versions, filepath.Base(folder), err
}
