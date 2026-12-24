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
// whoever records an order can do instead. Absent: the list does not name it.
type NotAllowed struct {
	Reason, Instead string
	Absent          bool
}

func (n NotAllowed) Error() string { return n.Reason + n.Instead }

// CheckModel asks the project's settings, where Models lists what its charter
// allows an order to name. It is asked when an order is recorded, when its
// implementer starts and before each further turn, because the list can change.
// A field that this build does not know may be a condition that it would break,
// so it does not allow such an entry. outside says that the implementer has no
// sandbox: a model that needs one builds nothing there. effort is the one that
// the order names, or empty. If a model is listed twice, the first entry counts.
func (s *Store) CheckModel(name, effort string, outside bool) (found Listed, err error) {
	if name == "" {
		return found, nil
	}
	dir, err := s.project.ExistingOperations()
	if err != nil {
		return found, err
	}
	file, models, err := listed(dir)
	if err != nil {
		return found, err
	}
	var allowed []any
	for _, entry := range models {
		model, closed := entry["Model"], sandboxed(entry)
		maker, efforts := read(entry)
		if len(entry) == 0 {
			allowed = append(allowed, model)
		} else if model == name {
			fields := strings.Join(slices.Sorted(maps.Keys(entry)), ", ")
			return found, NotAllowed{Reason: fmt.Sprintf(UnknownField+"%s at %s in Models, so it does not allow that model.", fields, name), Instead: " Use another one, or give Model empty."}
		}
		if model != name {
			continue
		}
		if closed && outside {
			return found, NotAllowed{Reason: OffTheList + name + " outside the sandbox, where this conversation works."}
		}
		if effort != "" && len(efforts) > 0 && !slices.Contains(efforts, effort) {
			return found, NotAllowed{Reason: fmt.Sprintf("%s builds here at %s.", name, strings.Join(efforts, ", ")), Instead: " Use one of these, or give Effort empty."}
		}
		if effort == "" && len(efforts) > 0 {
			effort = efforts[0]
		}
		return Listed{maker, effort}, nil
	}
	return found, NotAllowed{fmt.Sprintf("model %q: Models in %s allows %q", name, file, allowed), "; use one of these, or give Model empty", true}
}

// Listed is what the list says of a model that it allows: whose it is, by the
// name of the login in Freehand's home, empty for Claude's, and the effort of the
// order, or else the first of the entry. It is empty if neither has one.
type Listed struct{ Maker, Effort string }

// read takes out of an entry what this build understands. A Maker or Efforts
// of another form stays in it, like a field that this build does not know.
func read(entry map[string]any) (maker string, efforts []string) {
	delete(entry, "Model")
	delete(entry, "Sandbox")
	if maker, _ = entry["Maker"].(string); maker != "" {
		delete(entry, "Maker")
	}
	list, _ := entry["Efforts"].([]any)
	for _, e := range list {
		effort, _ := e.(string)
		if effort == "" || checkEffort(effort) != nil {
			return maker, nil
		}
		efforts = append(efforts, effort)
	}
	if len(efforts) > 0 {
		delete(entry, "Efforts")
	}
	return maker, efforts
}

// CheckRole refuses a role whose setting names a model that the list gives to
// another maker, which would get the records of the whole project. Only an
// implementer can have one. records is the project's folder of records.
func CheckRole(records, role, model string) error {
	_, models, err := listed(records)
	for _, entry := range models {
		if entry["Model"] == model && entry["Maker"] != nil {
			return fmt.Errorf("the setting of %s names %s, which Models gives to the maker %v; only an implementer can have such a model", role, model, entry["Maker"])
		}
	}
	return err
}

// listed reads Models from the settings in the project's folder of records.
// Without production there are none, so no list.
func listed(records string) (file string, models []map[string]any, err error) {
	file = filepath.Join(records, "settings.json")
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil, nil
	} else if err != nil {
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
