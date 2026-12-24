package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
	Also                                []int `json:",omitempty"` // numbers of further findings of the same report, closed when it was ordered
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

// NotAllowed says why the project's list does not allow a model, and what
// whoever records an order can do instead.
type NotAllowed struct{ Reason, Instead string }

func (n NotAllowed) Error() string { return n.Reason + n.Instead }

// CheckModel asks the project's settings, where Models lists what its charter
// allows an order to name. It is asked when an order is recorded, when its
// implementer starts and before each further turn, because the list can change.
// A field that this build does not know may be a condition that it would break,
// so it does not allow such an entry. outside says that the implementer has no
// sandbox: a model that needs one builds nothing there.
func (s *Store) CheckModel(name string, outside bool) error {
	if name == "" {
		return nil
	}
	dir, err := s.project.ExistingOperations()
	if err != nil {
		return err
	}
	file, models, err := listed(dir)
	if err != nil {
		return err
	}
	var allowed []any
	for _, entry := range models {
		model, closed := entry["Model"], sandboxed(entry)
		delete(entry, "Model")
		delete(entry, "Sandbox")
		if len(entry) == 0 {
			allowed = append(allowed, model)
		} else if model == name {
			fields := strings.Join(slices.Sorted(maps.Keys(entry)), ", ")
			return NotAllowed{fmt.Sprintf(UnknownField+"%s at %s in Models, so it does not allow that model.", fields, name), " Use another one, or give Model empty."}
		}
		if model == name && closed && outside {
			return NotAllowed{Reason: OffTheList + name + " outside the sandbox, where this conversation works."}
		}
	}
	if !slices.Contains(allowed, any(name)) {
		return NotAllowed{fmt.Sprintf("model %q: Models in %s allows %q", name, file, allowed), "; use one of these, or give Model empty"}
	}
	return nil
}

// listed reads Models from the settings in the project's folder of records.
func listed(records string) (file string, models []map[string]any, err error) {
	file = filepath.Join(records, "settings.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return file, nil, err
	}
	var set struct{ Models []map[string]any }
	if err = json.Unmarshal(data, &set); err != nil {
		err = fmt.Errorf("%s: %w", file, err)
	}
	return file, set.Models, err
}

// Sandboxed says whether the project's list names a model that runs in the
// sandbox, as every one of another maker does. While it does, everything that
// implementers write runs there. records is the project's folder of records.
func Sandboxed(records string) (bool, error) {
	_, models, err := listed(records)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // It has no production, so no list.
	}
	return slices.ContainsFunc(models, sandboxed), err
}

func sandboxed(entry map[string]any) bool {
	sandbox, said := entry["Sandbox"]
	return said && sandbox != false || entry["Maker"] != nil
}

func checkEffort(level string) error {
	if level != "" && !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, level) {
		return fmt.Errorf("effort %q: use low, medium, high, xhigh or max, or leave it out", level)
	}
	return nil
}
