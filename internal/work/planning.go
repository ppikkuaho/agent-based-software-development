package work

import (
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// The manager reviews the designer's proposal to start planning. This is
// deliberately not a decision on a later plan or on an executable ticket.
const planningSchema = `
CREATE TABLE IF NOT EXISTS planning_reviews (
 ref TEXT PRIMARY KEY NOT NULL, output TEXT NOT NULL, job TEXT NOT NULL,
 source TEXT NOT NULL REFERENCES design_reviews(ref), previous TEXT REFERENCES planning_reviews(ref),
 decision TEXT NOT NULL, reason TEXT NOT NULL, reviewed TEXT NOT NULL
);`

func latestPlanning(q queryer, output string) (*DesignReview, error) {
	var r DesignReview
	err := q.QueryRow(`SELECT ref,output,job,coalesce(previous,''),decision,reason FROM planning_reviews WHERE output=? ORDER BY rowid DESC LIMIT 1`, output).Scan(&r.Ref, &r.Revision, &r.Assignment, &r.Previous, &r.Decision, &r.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func planningSource(q queryer, r DesignReview) (DesignStart, error) {
	var s DesignStart
	err := q.QueryRow(`SELECT d.revision,d.assignment,a.basis,d.review,d.started FROM design_starts d
 JOIN design_assignments a USING(revision,assignment)
 WHERE json_extract(d.finished,'$.Output')=? AND json_extract(d.finished,'$.PlanningJob')=?`, r.Revision, r.Assignment).Scan(&s.Revision, &s.ID, &s.Basis, &s.Review, &s.Started)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrStale
	}
	return s, err
}

// Retained material is read before the transaction. Recheck the review,
// current basis and source identity inside it before recording a decision.
func (s *Store) planningMaterial(r DesignReview, source DesignStart) (PlannerInput, error) {
	text, err := s.project.Revision(r.Revision)
	if err != nil {
		return PlannerInput{}, err
	}
	var d FunctionalDesign
	if err = json.Unmarshal([]byte(text), &d); err != nil {
		return PlannerInput{}, err
	}
	if d.Review != source.Review {
		return PlannerInput{}, ErrChanged
	}
	if err = d.validate(); err != nil {
		return PlannerInput{}, err
	}
	// A corrected submission needs the actual findings and earlier outputs
	// for the manager to recheck alignment, not just a link to the last one.
	for link := d.Return; link != nil; {
		if _, err = s.project.Revision(link.Decision); err != nil {
			return PlannerInput{}, err
		}
		prior, err := s.project.Revision(link.Output)
		if err != nil {
			return PlannerInput{}, err
		}
		var old FunctionalDesign
		if err = json.Unmarshal([]byte(prior), &old); err != nil {
			return PlannerInput{}, err
		}
		if old.Review != source.Review {
			return PlannerInput{}, ErrChanged
		}
		link = old.Return
	}
	current, err := currentArchitecture(s.db)
	if err != nil {
		return PlannerInput{}, err
	}
	offer, a, err := s.releasedDesign(current, source.ID, source.Review)
	if err != nil {
		return PlannerInput{}, err
	}
	if a != source.DesignAssignment {
		return PlannerInput{}, ErrChanged
	}
	if r.Previous != "" {
		if _, err = s.project.Revision(r.Previous); err != nil {
			return PlannerInput{}, err
		}
	}
	content, err := s.designContent(source.Revision, source.Review, offer, a)
	if err != nil {
		return PlannerInput{}, err
	}
	return PlannerInput{PlanningRequest: PlanningRequest{Job: r.Assignment, Output: r.Revision, Release: r.Ref}, Source: content, Functional: d}, nil
}

func (s *Store) ReviewPlanning(actor project.Session, c Comparison) (DesignReview, error) {
	if !completeRefs(c.Revision, c.Assignment, c.Reason) || (c.Decision != "hold" && c.Decision != "return" && c.Decision != "release") {
		return DesignReview{}, errors.New("planning review requires output, job, decision and reason")
	}
	r, err := s.retainComparison(actor, c)
	if err != nil {
		return DesignReview{}, err
	}
	var replay bool
	if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM planning_reviews WHERE ref=?)`, r.Ref).Scan(&replay); err != nil {
		return DesignReview{}, err
	}
	if replay {
		return r, nil
	}
	source, err := planningSource(s.db, r)
	if err != nil {
		return DesignReview{}, err
	}
	if _, err = s.planningMaterial(r, source); err != nil {
		return DesignReview{}, err
	}
	err = s.change(func(tx *sql.Tx) error {
		var known bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM planning_reviews WHERE ref=?)`, r.Ref).Scan(&known); err != nil || known {
			return err
		}
		if err := checkPlanningSource(tx, r, source); err != nil {
			return err
		}
		prior, err := latestPlanning(tx, r.Revision)
		if err != nil {
			return err
		}
		if (prior == nil && r.Previous != "") || (prior != nil && prior.Ref != r.Previous) {
			return ErrStale
		}
		// Until a return is claimed the manager can supersede it. A claim
		// moves the output to history, so checkPlanningSource then refuses.
		_, err = tx.Exec(`INSERT INTO planning_reviews(ref,output,job,source,previous,decision,reason,reviewed) VALUES(?,?,?,?,nullif(?,''),?,?,?)`, r.Ref, r.Revision, r.Assignment, source.Review, r.Previous, r.Decision, r.Reason, now())
		return err
	})
	if err != nil {
		return DesignReview{}, err
	}
	return r, nil
}

func checkPlanningSource(tx *sql.Tx, r DesignReview, source DesignStart) error {
	start, err := planningSource(tx, r)
	if err != nil {
		return err
	}
	if start != source {
		return ErrChanged
	}
	return checkDesignRelease(tx, start)
}

// The design goes on if the assignment is released with the text it was begun with.
func checkDesignRelease(tx *sql.Tx, start DesignStart) error {
	var released bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM `+currentOffer+` JOIN design_state a USING(revision) JOIN design_reviews r ON r.ref=a.review
 WHERE a.assignment=? AND a.basis=? AND a.designer=? AND r.decision='release')`, start.ID, start.Basis, start.Review).Scan(&released)
	if err == nil && !released {
		return ErrStale
	}
	return err
}
