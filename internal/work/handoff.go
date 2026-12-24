package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gui2/internal/project"
)

var (
	ErrAuthority = errors.New("project operation not authorized")
	ErrStale     = errors.New("design release is not current")
	ErrChanged   = errors.New("different input for an existing operation")
	ErrPaused    = errors.New("project paused")
)

func (s *Store) Pause(manager project.Session, paused bool) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	return s.change(func(tx *sql.Tx) error {
		if e, err := entry(tx, manager); err != nil {
			return err
		} else if e == nil {
			return ErrAuthority
		}
		if _, err := tx.Exec(`INSERT INTO production_changes SELECT ?1,?2,(SELECT slots FROM production_allowance),?3,?4 FROM project_control
 WHERE paused<>?2`, now(), paused, manager.Home, manager.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE project_control SET paused=?`, paused)
		return err
	})
}

// Release references retained design and review revisions.
type Release struct{ Stage, Revision, Review, Previous string }

// A post-merge correction uses a new ticket under the original stage.
// A fix ordered before acceptance belongs in the assessed version; a later
// fix does not rewrite it. Landing alone does not close the finding.
type Correction struct {
	Finding, Reviewer, ClosingCondition string
}

// Order is the ticket, not the role instruction. Sources and
// Revision refer to retained material, not the mutable working checkout.
type Order struct {
	Planned                                                          *OrderBasis `json:",omitempty"`
	Ticket, Stage, Revision                                          string
	Title, Goal, Size, Boundaries, Sources, Acceptance, Verification string
	ExpectedLines                                                    *uint  `json:",omitempty"`
	Kind                                                             string `json:",omitempty"`
	Sensitive                                                        *bool  `json:",omitempty"`
	Requires                                                         []string
	RequiresStages                                                   []StageRef  `json:",omitempty"`
	BeforeAcceptance                                                 *Correction `json:",omitempty"`
	PostAcceptance                                                   *Correction `json:",omitempty"`
	Effort                                                           string      `json:",omitempty"` // empty for the role's own
	Model                                                            string      `json:",omitempty"` // of the first implementer; empty for the role's own
	Files                                                            []string    `json:",omitempty"` // paths from the root of the repository
	FromTicket                                                       string      `json:",omitempty"` // the ticket that one without a design corrects
}

const repair = "repair"

var kinds = []string{"part", repair, "removal", "tests", "documents"}

func checkKind(kind string) error {
	if kind != "" && !slices.Contains(kinds, kind) {
		return fmt.Errorf("kind %q: use one of %s, or leave it out", kind, strings.Join(kinds, ", "))
	}
	return nil
}

func checkFiles(paths []string) error {
	for _, path := range paths {
		if path == "" || strings.HasPrefix(path, "/") || slices.Contains(strings.Split(path, "/"), "..") {
			return fmt.Errorf("file %q: use a path from the root of the repository, without ..", path)
		}
	}
	return nil
}

// checkModel asks the project's settings, where Models lists what its charter
// allows an order to name.
func (s *Store) checkModel(name string) error {
	if name == "" {
		return nil
	}
	dir, err := s.project.ExistingOperations()
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "settings.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var set struct{ Models []string }
	if err = json.Unmarshal(data, &set); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if !slices.Contains(set.Models, name) {
		return fmt.Errorf("model %q: Models in %s allows %q; use one of these, or leave it out", name, file, set.Models)
	}
	return nil
}

func checkEffort(level string) error {
	if level != "" && !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, level) {
		return fmt.Errorf("effort %q: use low, medium, high, xhigh or max, or leave it out", level)
	}
	return nil
}
