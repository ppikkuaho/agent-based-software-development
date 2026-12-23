package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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

// AuthorizePrepared records the manager's separate authorization for the
// assisted handover. The caller supplies the actual locked session and the
// decision reference, not a role name. No production job is started here.
func (s *Store) AuthorizePrepared(manager project.Session, decision string, slots int) error {
	if manager != s.project.Manager || strings.TrimSpace(decision) == "" || slots < 0 {
		return ErrAuthority
	}
	return s.change(func(tx *sql.Tx) error {
		normal, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if normal != nil && strings.TrimSpace(normal.AuthorizationRef) == strings.TrimSpace(decision) {
			return ErrAuthority
		}
		var used bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM production_allowance WHERE decision=?)`, strings.TrimSpace(decision)).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrAuthority
		}
		_, err = tx.Exec(`INSERT INTO authority(singleton,manager_home,manager_id,decision,slots)
		 VALUES(1,?,?,?,?) ON CONFLICT(singleton) DO NOTHING`, manager.Home, manager.ID, decision, slots)
		if err != nil {
			return err
		}
		var same bool
		if err = tx.QueryRow(`SELECT manager_home=? AND manager_id=? AND decision=? AND slots=? FROM authority`, manager.Home, manager.ID, decision, slots).Scan(&same); err != nil {
			return err
		}
		if !same {
			return ErrChanged
		}
		return nil
	})
}

func (s *Store) Pause(manager project.Session, paused bool) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	res, err := s.db.Exec(`UPDATE project_control SET paused=?
 WHERE EXISTS(SELECT 1 FROM authority) OR EXISTS(SELECT 1 FROM production_entry)`, paused)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrAuthority
	}
	return err
}

// Release references retained design and review revisions. Previous is empty
// only on the first release. An old replay cannot put the old design back.
type Release struct{ Stage, Revision, Review, Previous string }

func (s *Store) Release(manager project.Session, r Release) error {
	if manager != s.project.Manager || r.Stage == "" || r.Revision == "" || r.Review == "" {
		return ErrAuthority
	}
	return s.change(func(tx *sql.Tx) error {
		if _, err := active(tx); err != nil {
			return err
		}
		if err := preparedStage(tx, r.Stage, r.Revision); err != nil {
			return err
		}
		var review, previous string
		err := tx.QueryRow(`SELECT review,previous FROM releases WHERE stage=? AND revision=?`, r.Stage, r.Revision).Scan(&review, &previous)
		if err == nil {
			if review != r.Review || previous != r.Previous {
				return ErrChanged
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = current(tx, r.Stage, r.Previous); err != nil {
			return err
		}
		// No silent replacement of an order already being implemented.
		var affected string
		err = tx.QueryRow(`SELECT t.ticket FROM tickets t
		 WHERE t.completed IS NULL AND EXISTS (SELECT 1 FROM attempts WHERE ticket=t.ticket)
		 AND (t.stage=? OR EXISTS (
		  SELECT 1 FROM json_each(t.details,'$.RequiresStages') dep
		  WHERE json_extract(dep.value,'$.Stage')=? AND json_extract(dep.value,'$.Revision')=?
		 ))`, r.Stage, r.Stage, r.Previous).Scan(&affected)
		if err == nil {
			return fmt.Errorf("review impact on started ticket %s", affected)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(`INSERT INTO releases(stage,revision,review,previous) VALUES(?,?,?,?)`, r.Stage, r.Revision, r.Review, r.Previous)
		return err
	})
}

func current(tx *sql.Tx, stage, revision string) error {
	var latest string
	err := tx.QueryRow(`SELECT r.revision FROM releases r WHERE stage=? AND NOT EXISTS
	 (SELECT 1 FROM releases next WHERE next.stage=r.stage AND next.previous=r.revision)`, stage).Scan(&latest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if latest != revision {
		return ErrStale
	}
	return nil
}

// A post-merge correction uses a new ticket under the original stage.
// A fix ordered before acceptance belongs in the assessed version; a later
// fix does not rewrite it. Landing alone does not close the finding.
type Correction struct {
	Finding, Reviewer, ClosingCondition string
}

// Order is the prepared ticket, not the role instruction. Sources and
// Revision refer to retained material, not the mutable working checkout.
type Order struct {
	Planned                                                          *OrderBasis `json:",omitempty"`
	Ticket, Stage, Revision                                          string
	Title, Goal, Size, Boundaries, Sources, Acceptance, Verification string
	Requires                                                         []string
	RequiresStages                                                   []StageRef  `json:",omitempty"`
	BeforeAcceptance                                                 *Correction `json:",omitempty"`
	PostAcceptance                                                   *Correction `json:",omitempty"`
	Effort                                                           string      `json:",omitempty"` // empty for the role's own
}

func checkEffort(level string) error {
	if level != "" && !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, level) {
		return fmt.Errorf("effort %q: use low, medium, high, xhigh or max, or leave it out", level)
	}
	return nil
}

func (s *Store) Prepare(manager project.Session, o Order) error {
	if manager != s.project.Manager || o.Planned != nil || o.BeforeAcceptance != nil {
		return ErrAuthority
	}
	if o.Ticket == "" || o.Stage == "" || o.Revision == "" || o.Title == "" || o.Goal == "" || o.Size == "" || o.Boundaries == "" || o.Sources == "" || o.Acceptance == "" || o.Verification == "" {
		return errors.New("incomplete prepared order")
	}
	if err := checkEffort(o.Effort); err != nil {
		return err
	}
	for _, ref := range o.RequiresStages {
		if ref.Stage == "" || ref.Revision == "" || ref.Stage == o.Stage {
			return errors.New("stage dependency must name a different stage and its revision")
		}
	}
	data, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return s.change(func(tx *sql.Tx) error {
		if err := preparedStage(tx, o.Stage, o.Revision); err != nil {
			return err
		}
		var planned bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM plan_tickets WHERE ticket=?)`, o.Ticket).Scan(&planned); err != nil {
			return err
		}
		if planned {
			return fmt.Errorf("%w: cannot replace a planner ticket with a prepared order", ErrChanged)
		}
		var old, revision string
		err := tx.QueryRow(`SELECT details,revision FROM tickets WHERE ticket=?`, o.Ticket).Scan(&old, &revision)
		if err == nil {
			if old == string(data) {
				return nil
			}
			if revision == o.Revision || o.PostAcceptance != nil {
				return ErrChanged
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = active(tx); err != nil {
			return err
		}
		if err = current(tx, o.Stage, o.Revision); err != nil {
			return err
		}
		accepted, err := acceptance(tx, StageRef{o.Stage, o.Revision})
		if err != nil {
			return err
		}
		if accepted != nil && o.PostAcceptance == nil {
			return errors.New("stage already accepted; new scope requires another release")
		}
		if fix := o.PostAcceptance; fix != nil {
			if accepted == nil || strings.TrimSpace(fix.Finding) == "" || strings.TrimSpace(fix.Reviewer) == "" || strings.TrimSpace(fix.ClosingCondition) == "" {
				return errors.New("post-acceptance correction needs the accepted stage, finding, reviewer and closing condition")
			}
		}
		res, err := tx.Exec(`INSERT INTO tickets(ticket,stage,revision,details) VALUES(?,?,?,?)
		 ON CONFLICT(ticket) DO UPDATE SET revision=excluded.revision,details=excluded.details
		 WHERE stage=excluded.stage AND NOT EXISTS(SELECT 1 FROM attempts WHERE ticket=excluded.ticket)`, o.Ticket, o.Stage, o.Revision, string(data))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrChanged
		}
		if err != nil {
			return err
		}
		return checkDependencies(tx, o.Ticket)
	})
}

func preparedStage(tx *sql.Tx, stage, revision string) error {
	var normal bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=? OR (stage=? AND revision=?))`, stage, stage, revision).Scan(&normal)
	if err == nil && normal {
		return ErrAuthority
	}
	return err
}
