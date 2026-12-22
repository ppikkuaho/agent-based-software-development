package work

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"

	"gui2/internal/project"
)

// Basis references the complete versioned assignment with the requirements,
// interfaces and constraints it relies on. A stable name alone cannot carry
// a release to the next offer.
type DesignAssignment struct{ ID, Basis string }

type ArchitectureOffer struct {
	Job, Revision, Previous, Trace, Rationale string
	Assignments                               []DesignAssignment
}

type ArchitectureView struct {
	Offer             ArchitectureOffer
	Current           bool
	Reviews           map[string]DesignReview // by assignment; absent means held
	Active            *DesignStart            `json:",omitempty"`
	NeedsImpactReview bool
}

const architectureSchema = `
CREATE TABLE IF NOT EXISTS architecture_offers (
 revision TEXT PRIMARY KEY NOT NULL, previous TEXT NOT NULL UNIQUE,
 job TEXT NOT NULL, trace TEXT NOT NULL, rationale TEXT NOT NULL, offered TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS design_assignments (
 revision TEXT NOT NULL REFERENCES architecture_offers(revision),
 assignment TEXT NOT NULL, basis TEXT NOT NULL, inherited TEXT REFERENCES design_reviews(ref),
 PRIMARY KEY(revision,assignment)
);
CREATE TABLE IF NOT EXISTS design_reviews (
 ref TEXT PRIMARY KEY NOT NULL, revision TEXT NOT NULL, assignment TEXT NOT NULL,
 previous TEXT REFERENCES design_reviews(ref), decision TEXT NOT NULL, reason TEXT NOT NULL, reviewed TEXT NOT NULL,
 FOREIGN KEY(revision,assignment) REFERENCES design_assignments(revision,assignment)
);
CREATE VIEW IF NOT EXISTS design_state AS
 SELECT a.revision,a.assignment,a.basis,a.rowid AS position,
 coalesce((SELECT r.ref FROM design_reviews r WHERE r.revision=a.revision AND r.assignment=a.assignment ORDER BY r.rowid DESC LIMIT 1), a.inherited) AS review
 FROM design_assignments a;`

func currentArchitecture(tx queryer) (string, error) {
	var revision string
	err := tx.QueryRow(`SELECT revision FROM architecture_offers o WHERE NOT EXISTS (SELECT 1 FROM architecture_offers n WHERE n.previous=o.revision)`).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return revision, err
}

func architecture(tx *sql.Tx, revision string) (ArchitectureView, error) {
	v := ArchitectureView{Reviews: make(map[string]DesignReview)}
	o := &v.Offer
	o.Revision = revision
	err := tx.QueryRow(`SELECT previous,job,trace,rationale FROM architecture_offers WHERE revision=?`, revision).Scan(&o.Previous, &o.Job, &o.Trace, &o.Rationale)
	if err != nil {
		return v, err
	}
	current, err := currentArchitecture(tx)
	if err != nil {
		return v, err
	}
	v.Current = current == revision
	rows, err := tx.Query(`SELECT a.assignment,a.basis,coalesce(a.review,'') FROM design_state a WHERE a.revision=? ORDER BY a.position`, revision)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var a DesignAssignment
		var ref string
		if err = rows.Scan(&a.ID, &a.Basis, &ref); err != nil {
			return v, err
		}
		o.Assignments = append(o.Assignments, a)
		if ref != "" {
			r, err := designReview(tx, ref)
			if err != nil {
				return v, err
			}
			v.Reviews[a.ID] = r
		}
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	if v.Current {
		v.Active, err = activeDesign(tx)
		// Only an uninterrupted, identical basis can inherit this exact review.
		// A new release cannot retarget a designer already at work.
		if v.Active != nil {
			v.NeedsImpactReview = v.Reviews[v.Active.ID].Ref != v.Active.Review
		}
	}
	return v, err
}

// Architecture reports current impact only for the current offer. History
// keeps the actual prior reviews, not a reconstruction from today's release.
func (s *Store) Architecture(revision string) (ArchitectureView, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ArchitectureView{}, err
	}
	defer tx.Rollback()
	return architecture(tx, revision)
}

func completeRefs(refs ...string) bool {
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			return false
		}
	}
	return true
}

// offerArchitecture is a complete snapshot, not an edit to a mutable job
// list. Only a contiguous identical basis can inherit a release. A previous
// hold or return follows the exact basis even across removal or reversion.
func (s *Store) offerArchitecture(actor project.Session, o ArchitectureOffer) error {
	if !completeRefs(o.Job, o.Revision, o.Trace, o.Rationale) || len(o.Assignments) == 0 {
		return errors.New("architecture, trace, rationale and assignments required")
	}
	seen := make(map[string]bool)
	for _, a := range o.Assignments {
		if !completeRefs(a.ID, a.Basis) || seen[a.ID] {
			return errors.New("invalid or duplicate design assignment")
		}
		seen[a.ID] = true
	}
	return s.change(func(tx *sql.Tx) error {
		if err := architect(tx, s.project.Manager, actor, o.Job); err != nil {
			return err
		}
		old, err := architecture(tx, o.Revision)
		if err == nil {
			if !reflect.DeepEqual(old.Offer, o) {
				return ErrChanged
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		current, err := currentArchitecture(tx)
		if err != nil {
			return err
		}
		if current != o.Previous {
			return ErrStale
		}
		if _, err = tx.Exec(`INSERT INTO architecture_offers(revision,previous,job,trace,rationale,offered) VALUES(?,?,?,?,?,?)`, o.Revision, o.Previous, o.Job, o.Trace, o.Rationale, now()); err != nil {
			return err
		}
		for _, a := range o.Assignments {
			_, err = tx.Exec(`INSERT INTO design_assignments(revision,assignment,basis,inherited) VALUES(?1,?2,?3,
			 coalesce((SELECT review FROM design_state WHERE revision=?4 AND assignment=?2 AND basis=?3),
			 (SELECT CASE WHEN r.decision<>'release' THEN r.ref END FROM design_reviews r
			 JOIN design_assignments a USING(revision,assignment) WHERE a.assignment=?2 AND a.basis=?3
			 ORDER BY r.rowid DESC LIMIT 1)))`, o.Revision, a.ID, a.Basis, o.Previous)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func architect(q queryer, manager, actor project.Session, job string) error {
	e, err := entry(q, manager)
	if err != nil {
		return err
	}
	if e == nil || e.ArchitectureJob != job {
		return ErrAuthority
	}
	var attached bool
	if err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND home=? AND session=?)`, job, actor.Home, actor.ID).Scan(&attached); err != nil {
		return err
	}
	if !attached {
		return ErrAuthority
	}
	return nil
}

type ArchitectureReturn struct {
	TurnTarget
	Revision   string
	Comparison Comparison
}

// A return can survive an unrelated change to the offer. Supply the
// original comparison but use today's offer as the next revision's parent.
func returnedArchitecture(q queryer, decision string) (job, revision string, err error) {
	revision, err = currentArchitecture(q)
	if err != nil {
		return
	}
	err = q.QueryRow(`SELECT o.job FROM architecture_offers o JOIN design_state s USING(revision)
 JOIN design_reviews r ON r.ref=s.review WHERE o.revision=? AND r.ref=? AND r.decision='return'`, revision, decision).Scan(&job)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrStale
	}
	return
}

func (s *Store) ArchitectureReturn(decision string) (ArchitectureReturn, error) {
	var c ArchitectureReturn
	job, revision, err := returnedArchitecture(s.db, decision)
	if err != nil {
		return c, err
	}
	c.Revision = revision
	c.TurnTarget, err = turnTarget(s.db, job, decision)
	if err != nil {
		return c, err
	}
	c.Comparison, err = s.comparison(decision)
	return c, err
}

func (s *Store) TakeArchitectureReturn(c ArchitectureReturn, evidence string) (Reservation, error) {
	err := s.change(func(tx *sql.Tx) error {
		job, revision, err := returnedArchitecture(tx, c.Request)
		if err != nil {
			return err
		}
		if job != c.Job || revision != c.Revision {
			return ErrStale
		}
		return c.reserve(tx, evidence)
	})
	if err != nil {
		return Reservation{}, err
	}
	return c.reservation(evidence), nil
}

// ReadArchitecture never creates operating state or migrates a project.
func ReadArchitecture(p project.Project, revision string) (ArchitectureView, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return ArchitectureView{}, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return ArchitectureView{}, err
	}
	defer s.Close()
	return s.Architecture(revision)
}
