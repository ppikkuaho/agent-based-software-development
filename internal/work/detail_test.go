package work_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

func TestDetailPreservesReviewedWork(t *testing.T) {
	p, s, read, edit := planningPair(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	planner := project.Session{Home: p.Manager.Home, ID: "planner"}
	first, err := s.TakeFirstPlanning(read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	owner, err := s.RecordPlan(planner, reader)
	must(err)
	target, err := s.PlannerTarget()
	must(err)
	second, err := s.TakeNextPlanning(target, edit, t.TempDir())
	must(err)
	must(s.AttachInitial(second, planner))
	editor := work.ImplementationPlan{PlanningRequest: edit, Sequence: "after display", Parallel: "none", Verification: "verify edit", Alignment: "checked editor", Tickets: []work.PlannedTicket{{Ticket: "E", Stage: "edit", Title: "Edit", Description: "retain conflict", Size: "medium"}}}

	initial, err := s.RecordPlan(planner, editor)
	must(err)
	// A ticket-only graph would accept T -> E, yet E already needs
	// acceptance of read, which cannot happen without T.
	cycle := reader
	cycle.Previous = owner.Revision
	cycle.Tickets = append([]work.PlannedTicket(nil), reader.Tickets...)
	cycle.Tickets[0].Requires = []string{"E"}
	if _, err = s.RecordPlan(planner, cycle); err == nil {
		t.Fatal("mixed ticket and capability cycle")
	}
	editor.Previous = initial.Revision
	editor.Tickets[0].Requires = []string{"T"}
	initial, err = s.RecordPlan(planner, editor)
	must(err)
	d := work.TicketDetail{Ticket: "E", Plans: []string{initial.Revision}, Goal: "preserve user edits", Boundaries: "editor only", Sources: "current reader interface", Verification: "simulate conflict"}
	if _, err = s.Detail(p.Manager, d); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	if _, err = s.Detail(planner, d); !errors.Is(err, work.ErrDependency) {
		t.Fatal("no external stage", err)
	}
	d.RequiresStages = []work.StageRef{{Stage: "read", Revision: edit.Output}}
	if _, err = s.Detail(planner, d); !errors.Is(err, work.ErrDependency) {
		t.Fatal("wrong stage version", err)
	}
	d.RequiresStages[0].Revision = read.Output
	receipt, err := s.Detail(planner, d)
	must(err)
	order := func(ref string) work.Order {
		raw, err := p.Revision(ref)
		must(err)
		var o work.Order
		must(json.Unmarshal([]byte(raw), &o))
		return o
	}
	o := order(receipt.Revision)
	if o.Ticket != "E" || o.Title != "Edit" || o.Size != "medium" || o.Planned.Description != "retain conflict" || !slices.Equal(o.Requires, []string{"T"}) || !slices.Equal(o.RequiresStages, d.RequiresStages) || len(o.Planned.Coverage) != 1 || o.Planned.Coverage[0].Criteria != "retain conflict" {
		t.Fatal(o)
	}
	if err = s.Prepare(p.Manager, o); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("prepared authority leak", err)
	}
	editor.Previous = initial.Revision
	editor.Shared = []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: owner.Revision}}
	shared, err := s.RecordPlan(planner, editor)
	must(err)
	again, err := s.Detail(planner, d)
	must(err)
	if again != receipt {
		t.Fatal(again)
	}
	d.Goal = "different goal"
	d.Previous = receipt.Revision
	if _, err = s.Detail(planner, d); !errors.Is(err, work.ErrStale) {
		t.Fatal("superseded plan", err)
	}
	combined := work.TicketDetail{Ticket: "T", Plans: []string{owner.Revision}, Goal: "read and edit", Boundaries: "read and edit only", Sources: "current code", Verification: "check both"}
	if _, err = s.Detail(planner, combined); !errors.Is(err, work.ErrStale) {
		t.Fatal("omitted coverage", err)
	}
	combined.Plans = append(combined.Plans, shared.Revision)
	joint, err := s.Detail(planner, combined)
	must(err)
	together := order(joint.Revision)
	if len(together.RequiresStages) != 0 || len(together.Planned.Coverage) != 2 || together.Ticket != "T" || together.Title != "Load" {
		t.Fatal(together)
	}
	if _, err = s.Take("T", joint.Revision); !errors.Is(err, work.ErrAuthority) {
		t.Fatal("unapproved execution", err)
	}
	_, err = s.ReviewPlanning(p.Manager, work.Comparison{Revision: edit.Output, Assignment: edit.Job, Previous: edit.Release, Decision: "hold", Reason: "new example", Evidence: "clarify"})
	must(err)
	retry, err := work.Open(p)
	must(err)
	defer retry.Close()
	again, err = retry.Detail(planner, combined)
	must(err)
	if again != joint {
		t.Fatal(again)
	}
	combined.Previous = joint.Revision
	combined.Verification = "amend"
	if _, err = retry.Detail(planner, combined); !errors.Is(err, work.ErrStale) {
		t.Fatal("held source", err)
	}
	inv, err := work.Inspect(p)
	must(err)
	if len(inv.Details) != 2 || len(inv.Attempts) != 0 || inv.Authorized {
		t.Fatal(inv)
	}
}
