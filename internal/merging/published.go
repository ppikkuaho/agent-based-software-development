package merging

import (
	"errors"
	"slices"
	"strings"

	"gui2/internal/development"
	"gui2/internal/work"
)

// Base is the tip of main, made available in the project's folder without
// moving anything there.
func (m Merger) Base() (string, error) {
	tip, err := m.git("rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return "", err
	}
	return tip, m.fetch(tip)
}

func (m Merger) fetch(commit string) error {
	_, err := development.GitAgain(m.Workspace, "fetch", "-q", "--no-tags", "--no-write-fetch-head", m.Authority, commit)
	return err
}

// mainline has the versions of main that were checked, the newest first.
func (m Merger) mainline() ([]string, error) {
	history, err := m.git("rev-list", "--first-parent", "--invert-grep", "--fixed-strings", "--grep="+unchecked, "refs/heads/main")
	return strings.Fields(history), err
}

// MainlineAt is the published history up to that version. A commit of a side
// branch is refused, and one that was checked only together with later ones:
// nobody ever got that version.
func (m Merger) MainlineAt(version string) ([]string, error) {
	mainline, err := m.mainline()
	if err != nil {
		return nil, err
	}
	at := slices.Index(mainline, version)
	if at < 0 {
		return nil, errors.New("assessment must name a published mainline commit")
	}
	return mainline[at:], nil
}

// Published is MainlineAt, and makes that version available in the project's
// folder.
func (m Merger) Published(version string) ([]string, error) {
	mainline, err := m.MainlineAt(version)
	if err != nil {
		return nil, err
	}
	return mainline, m.fetch(version)
}

// MergeCheck is how a version of main was checked before it was published. Run
// is the folder with the output. A check that had passed for the same files
// before was not run again and has none there.
type MergeCheck struct {
	Run     string `json:",omitempty"`
	Outcome string // pass or missing
	Reason  string `json:",omitempty"` // why it is missing, if known
}

// MergeCheck is a fact for a reviewer. A version that did not get to main
// through Run has none, and no other version's check stands in for it.
func (m Merger) MergeCheck(s *work.Store, version string) MergeCheck {
	id, err := s.MergedAs(version)
	switch {
	case err != nil:
		return MergeCheck{Outcome: "missing", Reason: err.Error()}
	case id == 0:
		return MergeCheck{Outcome: "missing"}
	}
	return MergeCheck{Run: m.output(id), Outcome: "pass"}
}
