package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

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
	for _, stage := range d.Stages {
		if stage.Stage == ref.Stage {
			return stage.Criteria, nil
		}
	}
	return "", ErrStale
}

func (s *Store) Assess(actor project.Session, a StageAssessment, covered Coverage) (Acceptance, error) {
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
		var review string
		err := tx.QueryRow(`SELECT r.review FROM normal_coverage c JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision WHERE c.stage=? AND c.revision=?`, a.Stage, a.Revision).Scan(&review)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStale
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
		if _, err = productionRoom(tx); err != nil {
			return err
		}
		if covered.Version != a.IntegratedVersion {
			return errors.New("different assessment version")
		}
		release, err := latestPlanning(tx, a.Revision)
		if err != nil {
			return err
		}
		if release == nil || release.Ref != review || release.Decision != "release" {
			return ErrStale
		}
		criteria, err := stageReady(tx, a.StageRef)
		if err != nil {
			return err
		}
		if criteria != expected {
			return ErrChanged
		}
		if err = checkPublications(tx, a.StageRef, covered.Publications, true); err != nil {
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

// Start from the complete planned set, not just the attempts that happened
// to finish. Shared work remains one ticket with distinct stage judgments.
func stageReady(tx *sql.Tx, ref StageRef) (string, error) {
	rows, err := tx.Query(`SELECT w.ticket,t.details FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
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
			return "", fmt.Errorf("planned ticket %s has not been delivered", ticket)
		}
		if _, err = activeTicket(tx, ticket); err != nil {
			return "", err
		}
		var o Order
		if err = json.Unmarshal([]byte(raw.String), &o); err != nil {
			return "", err
		}
		if o.Planned == nil {
			return "", ErrChanged
		}
		index := slices.IndexFunc(o.Planned.Coverage, func(c OrderStage) bool { return c.StageRef == ref })
		if index < 0 {
			return "", ErrChanged
		}
		stage := o.Planned.Coverage[index]
		if criteria != "" && criteria != stage.Criteria {
			return "", ErrChanged
		}
		criteria = stage.Criteria
		// Internal prerequisites did not delay the shared implementation.
		// They do still apply when assessing each capability separately.
		for _, required := range stage.Requires {
			var dep StageRef
			for _, c := range o.Planned.Coverage {
				if c.Stage == required {
					dep = c.StageRef
				}
			}
			for _, external := range o.RequiresStages {
				if external.Stage == required {
					dep = external
				}
			}
			if dep.Stage == "" {
				return "", ErrDependency
			}
			prior, err := acceptance(tx, StageRef{stageKey(dep), dep.Revision})
			if err != nil {
				return "", err
			}
			if prior == nil {
				return "", fmt.Errorf("%w: stage %s not accepted", ErrDependency, required)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if criteria == "" {
		return "", ErrStale
	}
	return criteria, nil
}
