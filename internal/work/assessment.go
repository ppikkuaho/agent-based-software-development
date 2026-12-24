package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"gui2/internal/project"
)

// The coordinator supplies a judgment on a particular integrated version.
// Derive the assessor and the criteria; neither is a caller-selected label.
type StageAssessment struct {
	StageRef
	IntegratedVersion, Evidence string
}

func coordinator(q queryer, actor project.Session) error {
	var ok bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM production_entry e JOIN initial_launches l ON l.job=e.coordinator WHERE l.home=? AND l.session=?)`, actor.Home, actor.ID).Scan(&ok)
	if err == nil && !ok {
		return ErrAuthority
	}
	return err
}

func (s *Store) CheckCoordinator(actor project.Session) error { return coordinator(s.db, actor) }

func (s *Store) stageCriteria(ref StageRef) (string, error) {
	raw, err := s.project.Revision(ref.Revision)
	if err != nil {
		return "", err
	}
	var d FunctionalDesign
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return "", err
	}
	return d.criteria(ref.Stage)
}

func (d FunctionalDesign) criteria(name string) (string, error) {
	for _, stage := range d.Stages {
		if stage.Stage == name {
			return stage.Criteria, nil
		}
	}
	return "", ErrStale
}

// Mainline is the published history up to the version assessed. A later main
// tip does not change that version.
func (s *Store) Assess(actor project.Session, a StageAssessment, mainline []string) (Acceptance, error) {
	if err := coordinator(s.db, actor); err != nil {
		return Acceptance{}, err
	}
	if !completeRefs(a.Stage, a.Revision, a.IntegratedVersion, a.Evidence) {
		return Acceptance{}, errors.New("stage, design output, integrated version and assessment evidence required")
	}
	key := StageRef{stageKey(a.StageRef), a.Revision}
	expected, materialErr := s.stageCriteria(a.StageRef)
	var result Acceptance
	err := s.change(func(tx *sql.Tx) error {
		if err := coordinator(tx, actor); err != nil {
			return err
		}
		_, err := normalReview(tx, a.StageRef)
		if errors.Is(err, sql.ErrNoRows) {
			return nothingOnMain(a.StageRef)
		}
		if err != nil {
			return err
		}
		old, err := acceptance(tx, key)
		if err != nil {
			return err
		}
		if old != nil {
			if old.Relay != actor || old.IntegratedVersion != a.IntegratedVersion || old.Evidence != a.Evidence {
				return ErrChanged
			}
			result = *old
			result.Stage = a.Stage
			return nil
		}
		if materialErr != nil {
			return materialErr
		}
		if len(mainline) == 0 || mainline[0] != a.IntegratedVersion {
			return errors.New("different assessment version")
		}
		if err = released(tx, a.Revision); err != nil {
			return err
		}
		criteria, err := stageReady(tx, a.StageRef)
		if err != nil {
			return err
		}
		if criteria != expected {
			return ErrChanged
		}
		if err = checkPublications(tx, a.StageRef, mainline); err != nil {
			return err
		}
		result = Acceptance{Assessment: Assessment{StageRef: a.StageRef, IntegratedVersion: a.IntegratedVersion, Criteria: criteria, Evidence: a.Evidence, Assessor: actor.ID}, Relay: actor, Accepted: now()}
		_, err = tx.Exec(`INSERT INTO acceptances(stage,revision,integrated,criteria,evidence,assessor,relay_home,relay_id,accepted) VALUES(?,?,?,?,?,?,?,?,?)`, key.Stage, key.Revision, result.IntegratedVersion, criteria, result.Evidence, result.Assessor, actor.Home, actor.ID, result.Accepted)
		return err
	})
	if err != nil {
		return Acceptance{}, err
	}
	return result, nil
}

// Start from everything the stage consists of, not just the attempts that
// happened to finish. A withdrawn ticket is for the coordinator to judge. Shared
// work remains one ticket with distinct stage judgments.
func stageReady(tx *sql.Tx, ref StageRef) (string, error) {
	rows, err := tx.Query(`SELECT w.ticket,t.details FROM stage_work w
 LEFT JOIN normal_coverage c ON c.stage=w.stage AND c.revision=w.output AND c.ticket=w.ticket
 LEFT JOIN tickets t ON t.ticket=c.ticket WHERE w.stage=? AND w.output=?`, ref.Stage, ref.Revision)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var criteria string
	for rows.Next() {
		var ticket string
		var raw sql.NullString
		if err = rows.Scan(&ticket, &raw); err != nil {
			return "", err
		}
		if !raw.Valid {
			return "", fmt.Errorf("%w: planned ticket %s has not been delivered", ErrDependency, ticket)
		}
		if gone, err := isWithdrawn(tx, ticket); err != nil {
			return "", err
		} else if gone {
			continue
		}
		var o Order
		if err = json.Unmarshal([]byte(raw.String), &o); err != nil {
			return "", err
		}
		stage, _, err := stageObligations(o, ref)
		if err != nil {
			return "", err
		}
		if criteria != "" && criteria != stage.Criteria {
			return "", ErrChanged
		}
		criteria = stage.Criteria
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if criteria == "" {
		return "", nothingOnMain(ref)
	}
	return criteria, nil
}

// Its tickets were withdrawn, or the plan leaves it out and none has started.
func nothingOnMain(ref StageRef) error {
	return fmt.Errorf("%w: nothing of stage %s of design %s is on main. It can be accepted once a ticket for it is planned and merged", ErrDependency, ref.Stage, ref.Revision)
}

// A shared implementation can satisfy an internal prerequisite without a
// second ticket.
func stageObligations(o Order, ref StageRef) (OrderStage, []StageRef, error) {
	if o.Planned == nil {
		return OrderStage{}, nil, ErrChanged
	}
	var stage OrderStage
	bound := make(map[string]StageRef)
	for _, c := range o.Planned.Coverage {
		if c.StageRef == ref {
			stage = c
		}
		bound[c.Stage] = c.StageRef
	}
	if stage.Stage == "" {
		return stage, nil, ErrChanged
	}
	for _, c := range o.RequiresStages {
		bound[c.Stage] = c
	}
	var deps []StageRef
	for _, required := range stage.Requires {
		dep, ok := bound[required]
		if !ok {
			return stage, nil, ErrDependency
		}
		deps = append(deps, dep)
	}
	return stage, deps, nil
}

func normalReview(tx *sql.Tx, ref StageRef) (string, error) {
	var review string
	err := tx.QueryRow(`SELECT r.review FROM normal_coverage c JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision WHERE c.stage=? AND c.revision=?`, ref.Stage, ref.Revision).Scan(&review)
	return review, err
}

// released says that the latest decision on this design releases it, on an
// architecture that still stands. It is asked before new work begins.
func released(tx *sql.Tx, output string) error {
	return checkCurrentPlanning(tx, PlanningRequest{Job: "planning-" + output, Output: output})
}

// stageOnMain says whether work that needs this stage can start: every ticket
// that it consists of is on main. An accepted stage stays accepted,
// whatever becomes of its design, which may have no current plan any more.
func stageOnMain(tx *sql.Tx, ref StageRef) error {
	prior, err := acceptance(tx, StageRef{stageKey(ref), ref.Revision})
	if err != nil || prior != nil {
		return err
	}
	var ticket string
	var done bool
	err = tx.QueryRow(`SELECT w.ticket,t.completed IS NOT NULL AS done FROM stage_work w
 LEFT JOIN tickets t ON t.ticket=w.ticket WHERE w.stage=? AND w.output=? ORDER BY done,w.position NULLS LAST LIMIT 1`, ref.Stage, ref.Revision).Scan(&ticket, &done)
	if errors.Is(err, sql.ErrNoRows) {
		if err = released(tx, ref.Revision); err == nil {
			err = fmt.Errorf("%w: stage %s has no ticket yet", ErrDependency, ref.Stage)
		}
		return err
	}
	if err == nil && !done {
		err = unmet{NeedsTicket, ticket, ticket}
	}
	return err
}
