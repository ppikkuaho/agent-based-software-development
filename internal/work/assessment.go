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
		review, err := normalReview(tx, a.StageRef)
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
		if err = currentNormalReview(tx, a.Revision, review); err != nil {
			return err
		}
		criteria, err := stageReady(tx, a.StageRef, func(v StageVersion) bool { return slices.Contains(covered.Prerequisites, v) })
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
// Contains says whether the assessed version has that prerequisite in it.
func stageReady(tx *sql.Tx, ref StageRef, contains func(StageVersion) bool) (string, error) {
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
			return "", fmt.Errorf("%w: planned ticket %s has not been delivered", ErrDependency, ticket)
		}
		if gone, err := isWithdrawn(tx, ticket); err != nil {
			return "", err
		} else if gone {
			return "", fmt.Errorf("%w: ticket %s was withdrawn", ErrDependency, ticket)
		}
		var o Order
		if err = json.Unmarshal([]byte(raw.String), &o); err != nil {
			return "", err
		}
		stage, deps, err := stageObligations(o, ref)
		if err != nil {
			return "", err
		}
		if criteria != "" && criteria != stage.Criteria {
			return "", ErrChanged
		}
		criteria = stage.Criteria
		for _, dep := range deps {
			prior, err := acceptedPrerequisite(tx, dep)
			if err != nil {
				return "", err
			}
			if !contains(StageVersion{dep, prior.IntegratedVersion}) {
				return "", fmt.Errorf("%w: stage %s version not verified", ErrDependency, dep.Stage)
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

// A shared implementation can satisfy an internal prerequisite without a
// second ticket. Its acceptance still has to be in the assessed history.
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

func currentNormalReview(tx *sql.Tx, output, review string) error {
	r, err := latestPlanning(tx, output)
	if err != nil {
		return err
	}
	if r == nil || r.Ref != review || r.Decision != "release" {
		return ErrStale
	}
	source, err := planningSource(tx, *r)
	if err != nil {
		return err
	}
	return checkDesignRelease(tx, source)
}

// A confirmation is scoped to use as a prerequisite. It does not
// authorize a new corrective order against a historical release.
func prerequisiteReview(tx *sql.Tx, ref StageRef) (string, error) {
	var receipt, review string
	err := tx.QueryRow(`SELECT ref,review FROM prerequisite_reviews WHERE stage=? AND revision=? ORDER BY rowid DESC LIMIT 1`, stageKey(ref), ref.Revision).Scan(&receipt, &review)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err = currentNormalReview(tx, ref.Revision, review); errors.Is(err, ErrStale) {
		return "", nil
	}
	return receipt, err
}

func acceptedPrerequisite(tx *sql.Tx, ref StageRef) (*Acceptance, error) {
	prior, err := acceptedStage(tx, ref)
	if !errors.Is(err, ErrStale) {
		return prior, err
	}
	confirmed, err := prerequisiteReview(tx, ref)
	if err != nil {
		return nil, err
	}
	if confirmed == "" {
		return nil, unmet{Confirm, ref.Stage, "the design of stage " + ref.Stage + " changed, and the manager has not confirmed the stage"}
	}
	return acceptance(tx, StageRef{stageKey(ref), ref.Revision})
}

// A fresh release of the same output does not renew an older acceptance.
func acceptedStage(tx *sql.Tx, ref StageRef) (*Acceptance, error) {
	key := stageKey(ref)
	review, err := normalReview(tx, ref)
	missing := unmet{NeedsStage, ref.Stage, "stage " + ref.Stage + " not accepted"}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	if err = currentNormalReview(tx, ref.Revision, review); err != nil {
		return nil, err
	}
	prior, err := acceptance(tx, StageRef{key, ref.Revision})
	if err != nil {
		return nil, err
	}
	if prior == nil {
		return nil, missing
	}
	return prior, nil
}
