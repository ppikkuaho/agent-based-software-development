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

func (s *Store) ReviewComparison(actor project.Session, c Comparison) (DesignReview, error) {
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
	r := DesignReview{Ref: ref, Revision: c.Revision, Assignment: c.Assignment, Previous: c.Previous, Decision: c.Decision, Reason: c.Reason}
	// Reconcile a lost receipt before checking material for a new decision.
	if old, lookup := designReview(s.db, ref); lookup == nil {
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

// DesignInput contains the selected assignment and reviewed architecture, not
// the other assignments or the manager's private comparison evidence.
type DesignInput struct {
	Revision, Assignment, Review string
	Architecture, Basis          string
}

func (s *Store) DesignInput(revision, id, review string) (DesignInput, error) {
	v, err := s.Architecture(revision)
	if err != nil {
		return DesignInput{}, err
	}
	if !v.Current || v.Reviews[id].Ref != review || v.Reviews[id].Decision != "release" {
		return DesignInput{}, ErrStale
	}
	text, err := s.project.Revision(revision)
	if err != nil {
		return DesignInput{}, err
	}
	var manifest ArchitectureDraft
	if err = json.Unmarshal([]byte(text), &manifest); err != nil {
		return DesignInput{}, err
	}
	if manifest.Job != v.Offer.Job || manifest.Previous != v.Offer.Previous ||
		manifest.Trace != v.Offer.Trace || manifest.Rationale != v.Offer.Rationale ||
		!completeRefs(manifest.Architecture) || !slices.Equal(manifest.Assignments, v.Offer.Assignments) {
		return DesignInput{}, ErrChanged
	}
	for _, a := range manifest.Assignments {
		if a.ID != id {
			continue
		}
		basis, err := s.project.Revision(a.Basis)
		if err != nil {
			return DesignInput{}, err
		}
		return DesignInput{revision, id, review, manifest.Architecture, basis}, nil
	}
	return DesignInput{}, ErrChanged
}

// Resolve the exact references outside a write transaction. The caller must
// still recheck the current revision and decision when committing the change.
// Loss of another assignment's material must not strand independent work.
func (s *Store) checkDesignMaterial(revision, id, review string) error {
	v, err := s.Architecture(revision)
	if err != nil {
		return err
	}
	if !v.Current || v.Reviews[id].Ref != review {
		return ErrStale
	}
	for _, a := range v.Offer.Assignments {
		if a.ID != id {
			continue
		}
		refs := []string{revision, v.Offer.Trace, v.Offer.Rationale, a.Basis}
		if review != "" {
			refs = append(refs, review)
		}
		for _, ref := range refs {
			if _, err = s.project.Revision(ref); err != nil {
				return err
			}
		}
		return nil
	}
	return ErrStale
}
