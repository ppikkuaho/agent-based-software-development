package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"gui2/internal/project"
)

// ArchitectureDraft carries text, not file names. The manifest includes the
// previous revision, so correcting just the trace or an assignment produces
// a new offer even if the architecture document itself stays unchanged.
type ArchitectureDraft struct {
	Job, Previous, Architecture, Trace, Rationale string
	Assignments                                   []DesignAssignment
}

func (s *Store) OfferDraft(actor project.Session, draft ArchitectureDraft) (ArchitectureOffer, error) {
	var o ArchitectureOffer
	if err := architect(s.db, s.project.Manager, actor, draft.Job); err != nil {
		return o, err
	}
	if len(draft.Assignments) == 0 {
		return o, errors.New("design assignments required")
	}
	// Never rewrite the caller's slice to contain references on a retry.
	draft.Assignments = append([]DesignAssignment(nil), draft.Assignments...)
	for i := range draft.Assignments {
		a := &draft.Assignments[i]
		ref, err := s.project.Retain(a.Basis)
		if err != nil {
			return o, err
		}
		a.Basis = ref
	}
	if !completeRefs(draft.Architecture, draft.Trace, draft.Rationale) {
		return o, errors.New("architecture, trace and rationale required")
	}
	var err error
	if draft.Trace, err = s.project.Retain(draft.Trace); err != nil {
		return ArchitectureOffer{}, err
	}
	if draft.Rationale, err = s.project.Retain(draft.Rationale); err != nil {
		return ArchitectureOffer{}, err
	}
	manifest, err := json.Marshal(draft)
	if err != nil {
		return o, err
	}
	if o.Revision, err = s.project.Retain(string(manifest)); err != nil {
		return ArchitectureOffer{}, err
	}
	o.Trace, o.Rationale = draft.Trace, draft.Rationale
	o.Job, o.Previous, o.Assignments = draft.Job, draft.Previous, draft.Assignments
	if err = s.offerArchitecture(actor, o); err != nil {
		return ArchitectureOffer{}, err
	}
	return o, nil
}

type Comparison struct {
	Revision, Assignment, Previous, Decision, Reason, Evidence string
}

func (s *Store) comparison(ref string) (Comparison, error) {
	var c Comparison
	raw, err := s.project.Revision(ref)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal([]byte(raw), &c)
	return c, err
}

func (s *Store) retainComparison(actor project.Session, c Comparison) (DesignReview, error) {
	if actor != s.project.Manager {
		return DesignReview{}, ErrAuthority
	}
	if !completeRefs(c.Evidence) {
		return DesignReview{}, errors.New("comparison against original requirements required")
	}
	e, err := entry(s.db, actor)
	if err != nil {
		return DesignReview{}, err
	}
	if e == nil {
		return DesignReview{}, ErrAuthority
	}
	data, err := json.Marshal(c)
	if err != nil {
		return DesignReview{}, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return DesignReview{}, err
	}
	return DesignReview{Ref: ref, Revision: c.Revision, Assignment: c.Assignment, Previous: c.Previous, Decision: c.Decision, Reason: c.Reason}, nil
}

func (s *Store) ReviewComparison(actor project.Session, c Comparison) (DesignReview, error) {
	r, err := s.retainComparison(actor, c)
	if err != nil {
		return DesignReview{}, err
	}
	// Reconcile a lost receipt before checking material for a new decision.
	if old, lookup := designReview(s.db, r.Ref); lookup == nil {
		if old != r {
			return DesignReview{}, ErrChanged
		}
		return old, nil
	} else if !errors.Is(lookup, sql.ErrNoRows) {
		return DesignReview{}, lookup
	}
	if err = s.checkDesignMaterial(c.Revision, c.Assignment, c.Previous); err != nil {
		return DesignReview{}, err
	}
	if err = s.reviewDesign(actor, r); err != nil {
		return DesignReview{}, err
	}
	return r, nil
}

// Revision identifies the current offer used for admission. ReviewedRevision
// identifies the architecture that actually accompanied this release. They
// differ when an independent assignment survived a later offer unchanged.
type DesignInput struct {
	Revision, ReviewedRevision, Assignment, Review string
	Architecture, Basis                            string
}

func (s *Store) DesignInput(revision, id, review string) (DesignInput, error) {
	o, a, err := s.releasedDesign(revision, id, review)
	if err != nil {
		return DesignInput{}, err
	}
	var started bool
	if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM design_starts WHERE review=?)`, review).Scan(&started); err != nil {
		return DesignInput{}, err
	}
	if started {
		return DesignInput{}, ErrReserved
	}
	return s.designContent(revision, review, o, a)
}

func (s *Store) designContent(revision, review string, o ArchitectureOffer, a DesignAssignment) (DesignInput, error) {
	text, err := s.project.Revision(o.Revision)
	if err != nil {
		return DesignInput{}, err
	}
	var manifest ArchitectureDraft
	if err = json.Unmarshal([]byte(text), &manifest); err != nil {
		return DesignInput{}, err
	}
	if manifest.Job != o.Job || manifest.Previous != o.Previous || manifest.Trace != o.Trace || manifest.Rationale != o.Rationale ||
		!completeRefs(manifest.Architecture) || !slices.Equal(manifest.Assignments, o.Assignments) {
		return DesignInput{}, ErrChanged
	}
	basis, err := s.project.Revision(a.Basis)
	if err != nil {
		return DesignInput{}, err
	}
	return DesignInput{revision, o.Revision, a.ID, review, manifest.Architecture, basis}, nil
}

// A current assignment can inherit eligibility but cannot inherit permission
// to send new content. Resolve the original release even when it predates the
// current offer, and refuse a missing original rather than substituting it.
func (s *Store) releasedDesign(revision, id, review string) (ArchitectureOffer, DesignAssignment, error) {
	v, err := s.Architecture(revision)
	if err != nil {
		return ArchitectureOffer{}, DesignAssignment{}, err
	}
	if !v.Current || v.designers[id] != review || v.Reviews[id].Decision != "release" {
		return ArchitectureOffer{}, DesignAssignment{}, ErrStale
	}
	r, err := designReview(s.db, review)
	if err != nil {
		return ArchitectureOffer{}, DesignAssignment{}, err
	}
	a, err := s.requireMaterial(v.Offer, id, review)
	if err != nil {
		return ArchitectureOffer{}, DesignAssignment{}, err
	}
	if r.Revision == revision {
		return v.Offer, a, nil
	}
	original, err := s.Architecture(r.Revision)
	if err != nil {
		return ArchitectureOffer{}, DesignAssignment{}, err
	}
	if !slices.Contains(original.Offer.Assignments, a) {
		return ArchitectureOffer{}, DesignAssignment{}, ErrChanged
	}
	_, err = s.requireMaterial(original.Offer, id, review)
	if err != nil {
		return ArchitectureOffer{}, DesignAssignment{}, err
	}
	return original.Offer, a, nil
}

// Resolve the exact references outside a write transaction. The caller must
// still recheck the current revision and decision when committing the change.
func (s *Store) checkDesignMaterial(revision, id, review string) error {
	v, err := s.Architecture(revision)
	if err != nil {
		return err
	}
	if !v.Current || v.Reviews[id].Ref != review {
		return ErrStale
	}
	_, err = s.requireMaterial(v.Offer, id, review)
	return err
}

// Loss of another assignment's material must not strand independent work.
func (s *Store) requireMaterial(o ArchitectureOffer, id, review string) (DesignAssignment, error) {
	for _, a := range o.Assignments {
		if a.ID != id {
			continue
		}
		refs := []string{o.Revision, o.Trace, o.Rationale, a.Basis}
		if review != "" {
			refs = append(refs, review)
		}
		for _, ref := range refs {
			if _, err := s.project.Revision(ref); err != nil {
				return DesignAssignment{}, err
			}
		}
		return a, nil
	}
	return DesignAssignment{}, ErrStale
}
