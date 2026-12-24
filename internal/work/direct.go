package work

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// A ticket without a design. What stands in for one is kept in the form of a
// design with one stage, which is its own release. So its order, claim,
// landing, review and corrections are those of any planned ticket.
const undesigned = `(SELECT revision FROM releases WHERE review=revision)`

// ownRelease is the release of an order without a design.
func ownRelease(ref StageRef) Release {
	return Release{Stage: ref.Stage, Revision: ref.Revision, Review: ref.Revision}
}

func (r Release) undesigned() bool { return r.Review == r.Revision }

// orderedUndesigned has the orders without a plan, also before they start. Only
// the start records the release.
const orderedUndesigned = `(SELECT revision FROM detail_waits WHERE json_array_length(plans)=0)`

// directOrder is what buildOrder takes from the plans of any other ticket.
// Retaining the same text again, when the order is rebuilt, changes nothing.
func (s *Store) directOrder(o Order, d TicketDetail) (Order, []PlanningRequest, error) {
	if len(d.Plans) != 0 || !completeRefs(d.Title, d.Reason, d.Acceptance) || len(d.RequiresStages) != 0 {
		return Order{}, nil, errors.New("either the current Plans, or for a ticket without a design Title, Reason and Acceptance, optional FromTicket, ExpectedLines, Kind and Sensitive, and no RequiresStages")
	}
	stage := FunctionalStage{Stage: d.Title, Criteria: d.Acceptance}
	data, err := json.Marshal(struct {
		Ticket string
		FunctionalDesign
	}{d.Ticket, FunctionalDesign{Design: d.Reason, Stages: []FunctionalStage{stage}}})
	if err != nil {
		return Order{}, nil, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return Order{}, nil, err
	}
	o.Stage, o.Revision, o.Title, o.Acceptance = d.Title, ref, d.Title, d.Acceptance
	o.FromTicket, o.ExpectedLines, o.Kind, o.Sensitive = d.FromTicket, d.ExpectedLines, d.Kind, d.Sensitive
	o.Requires = addNames(nil, d.RequiresTickets)
	o.Planned = &OrderBasis{Description: d.Reason, Coverage: []OrderStage{{StageRef: StageRef{d.Title, ref}, Criteria: d.Acceptance}}}
	return o, nil, nil
}

// reviewDirect asks for the code review of a merged ticket without a design.
func reviewDirect(tx *sql.Tx, ticket, version string) error {
	_, err := tx.Exec(`INSERT INTO code_requests(job,stage,revision,integrated,publication,assignment,requested)
 SELECT ?1||ticket,stage,revision,?2,?2,revision,?3 FROM normal_coverage WHERE ticket=?4 AND revision IN `+undesigned, CodeReview+":direct:", version, now(), ticket)
	return err
}

// finishedDirect is the rule for a closed stage without the acceptance, which
// nobody gives a ticket without a design. A withdrawn one is not finished.
func (p StageProgress) finishedDirect() bool {
	return p.Merged > 0 && len(p.Open) == 1 && p.Open[0].Kind == OpenAcceptance
}

// mergeAsked tells such a review from one that the manager requested. What it
// was asked for with is its order.
func mergeAsked(assignment string, job ReviewJob) bool { return assignment == job.Revision }
