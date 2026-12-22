package work

import "testing"

func TestOneTicketCoversRelatedStages(t *testing.T) {
	design := FunctionalDesign{Stages: []FunctionalStage{{Stage: "open", Criteria: "locate a note"}, {Stage: "read", Criteria: "preserve lines", Requires: []string{"open"}}}}
	ticket := PlannedTicket{Ticket: "one", Title: "Load and display", Description: "open the selected note", Size: "small", Stage: "open", Also: []string{"read"}}
	p := ImplementationPlan{Sequence: "one change", Parallel: "none", Verification: "show the lines", Alignment: "checked", Tickets: []PlannedTicket{ticket}}
	if err := p.validate(design); err != nil {
		t.Fatal(err)
	}
	for _, also := range [][]string{nil, {"missing"}, {"open", "read"}, {"read", "read"}} {
		p.Tickets[0].Also = also
		if err := p.validate(design); err == nil {
			t.Fatal(also)
		}
	}
}
