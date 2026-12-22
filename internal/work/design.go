package work

import (
	"database/sql"
	"errors"

	"gui2/internal/project"
)

// Ref identifies the manager's comparison against the original requirements,
// trace and rationale. Previous names the decision the manager actually saw.
type DesignReview struct {
	Ref, Revision, Assignment, Previous, Decision, Reason string
}

func designReview(tx queryer, ref string) (DesignReview, error) {
	r := DesignReview{Ref: ref}
	err := tx.QueryRow(`SELECT revision,assignment,coalesce(previous,''),decision,reason FROM design_reviews WHERE ref=?`, ref).Scan(&r.Revision, &r.Assignment, &r.Previous, &r.Decision, &r.Reason)
	return r, err
}

func reviewedBasis(tx *sql.Tx, revision, id, expected string) (string, string, error) {
	current, err := currentArchitecture(tx)
	if err != nil {
		return "", "", err
	}
	if current != revision {
		return "", "", ErrStale
	}
	var basis, ref, decision string
	err = tx.QueryRow(`SELECT a.basis,coalesce(a.review,''),coalesce(r.decision,'') FROM design_state a LEFT JOIN design_reviews r ON a.review=r.ref WHERE a.revision=? AND a.assignment=?`, revision, id).Scan(&basis, &ref, &decision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && expected != ref) {
		return "", "", ErrStale
	}
	return basis, decision, err
}

func (s *Store) reviewDesign(manager project.Session, r DesignReview) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	if !completeRefs(r.Ref, r.Revision, r.Assignment, r.Reason) || (r.Decision != "hold" && r.Decision != "return" && r.Decision != "release") {
		return errors.New("design review requires a reference, assignment, decision and reason")
	}
	return s.change(func(tx *sql.Tx) error {
		e, err := entry(tx, manager)
		if err != nil {
			return err
		}
		if e == nil {
			return ErrAuthority
		}
		old, err := designReview(tx, r.Ref)
		if err == nil {
			if old != r {
				return ErrChanged
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, previous, err := reviewedBasis(tx, r.Revision, r.Assignment, r.Previous)
		if err != nil {
			return err
		}
		if previous == "return" {
			return errors.New("returned assignment requires a revised basis")
		}
		_, err = tx.Exec(`INSERT INTO design_reviews(ref,revision,assignment,previous,decision,reason,reviewed) VALUES(?,?,?,nullif(?,''),?,?,?)`, r.Ref, r.Revision, r.Assignment, r.Previous, r.Decision, r.Reason, now())
		return err
	})
}

var ErrDesignerBusy = errors.New("functional designer already assigned")

type DesignStart struct {
	DesignAssignment
	Revision, Review, Started string
}

// A review is specific to one assignment and survives only an unchanged
// basis. Use it to address the one process responsible for that release.
func DesignJob(review string) string { return "design-" + review }

// TakeDesign joins the active-designer charge and the launch reservation.
// A superseding offer cannot silently retarget an active designer.
func (s *Store) TakeDesign(revision, id, review, evidence string) (DesignStart, Reservation, error) {
	if _, _, err := s.releasedDesign(revision, id, review); err != nil {
		return DesignStart{}, Reservation{}, err
	}
	var result DesignStart
	reservation, err := s.reserveLaunch(DesignJob(review), evidence, func(tx *sql.Tx) error {
		e, err := entry(tx, s.project.Manager)
		if err != nil {
			return err
		}
		if e == nil {
			return ErrAuthority
		}
		basis, decision, err := reviewedBasis(tx, revision, id, review)
		if err != nil {
			return err
		}
		if decision != "release" {
			return errors.New("functional design not released")
		}
		active, err := activeDesign(tx)
		if err != nil {
			return err
		}
		if active != nil {
			return ErrDesignerBusy
		}
		result = DesignStart{DesignAssignment: DesignAssignment{id, basis}, Revision: revision, Review: review, Started: now()}
		_, err = tx.Exec(`INSERT INTO design_starts(revision,assignment,review,started) VALUES(?,?,?,?)`, revision, id, review, result.Started)
		return err
	})
	if err != nil {
		return DesignStart{}, Reservation{}, err
	}
	reservation.design = &result
	return result, reservation, nil
}

func activeDesign(tx *sql.Tx) (*DesignStart, error) {
	var item DesignStart
	err := tx.QueryRow(`SELECT s.revision,s.assignment,a.basis,s.review,s.started FROM design_starts s
 JOIN design_assignments a USING(revision,assignment) WHERE s.finished IS NULL`).Scan(&item.Revision, &item.ID, &item.Basis, &item.Review, &item.Started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}
