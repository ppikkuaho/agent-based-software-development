package work_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	first, err := s.TakeFirstPlanning(work.Planner, read, t.TempDir())
	must(err)
	must(s.AttachInitial(first, planner))
	reader := work.ImplementationPlan{PlanningRequest: read, Sequence: "read", Parallel: "none", Verification: "show text", Alignment: "checked", Tickets: []work.PlannedTicket{{Ticket: "T", Stage: "read", Title: "Load", Description: "Read text", Size: "small"}}}
	owner, err := s.RecordPlan(planner, reader)
	must(err)
	must(s.AssignPlanning(work.Planner, edit))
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
	if len(inv.Details) != 2 || len(inv.Attempts) != 0 || inv.Slots != nil {
		t.Fatal(inv)
	}
}

// The expected size, the kind and the mark reach the order, and the last two the history, from
// the plan or, without a design, from the planner's order. Texts without them
// stay as they were.
func TestWhatIsSaidOfATicket(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	text := func(ref string) string {
		raw, err := f.p.Revision(ref)
		f.must(err)
		return raw
	}
	expects := func(ref string, want *uint, kind string, mark *bool) {
		t.Helper()
		var o work.Order
		f.must(json.Unmarshal([]byte(text(ref)), &o))
		if !reflect.DeepEqual(o.ExpectedLines, want) || want == nil && strings.Contains(text(ref), "ExpectedLines") ||
			o.Kind != kind || kind == "" && strings.Contains(text(ref), `"Kind"`) ||
			!reflect.DeepEqual(o.Sensitive, mark) || mark == nil && strings.Contains(text(ref), "Sensitive") {
			t.Fatal(text(ref))
		}
	}
	lines, yes, no := uint(35), true, false
	plain := f.plan(f.read, "read", "", "T")
	if strings.Contains(text(plain), "ExpectedLines") || strings.Contains(text(plain), `"Kind"`) || strings.Contains(text(plain), "Sensitive") {
		t.Fatal(text(plain))
	}
	old := f.order(plain, "T")
	expects(old, nil, "", nil)
	var plan work.ImplementationPlan
	f.must(json.Unmarshal([]byte(text(plain)), &plan))
	refused := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "part, repair, removal, tests, documents") {
			t.Fatal(err)
		}
	}
	plan.Previous, plan.Tickets[0].ExpectedLines, plan.Tickets[0].Kind = plain, &lines, "feature"
	_, err := f.s.RecordPlan(f.planner, plan)
	refused(err)
	plan.Tickets[0].Kind, plan.Tickets[0].Sensitive = "part", &no
	sized, err := f.s.RecordPlan(f.planner, plan)
	f.must(err)
	d := work.TicketDetail{Ticket: "T", Plans: []string{sized.Revision}, Previous: old, Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	r, err := f.s.Detail(f.planner, d)
	f.must(err)
	expects(r.Revision, &lines, "part", &no)
	d.Previous, d.ExpectedLines = r.Revision, &lines
	if _, err = f.s.Detail(f.planner, d); err == nil {
		t.Fatal("the number of a planned ticket has two sources")
	}
	d.ExpectedLines, d.Kind = nil, "tests"
	if _, err = f.s.Detail(f.planner, d); err == nil {
		t.Fatal("the kind of a planned ticket has two sources")
	}
	d.Kind, d.Sensitive = "", &no
	if _, err = f.s.Detail(f.planner, d); err == nil {
		t.Fatal("the mark of a planned ticket has two sources")
	}
	marks := map[string]*bool{"D": &yes, "Z": &no, "N": nil}
	kinds := map[string]string{"D": "removal", "Z": "documents", "N": ""}
	none := uint(0)
	for ticket, want := range map[string]*uint{"D": &lines, "Z": &none, "N": nil} {
		d = work.TicketDetail{Ticket: ticket, Title: "Repair " + ticket, Reason: "r", Acceptance: "a", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v", ExpectedLines: want, Kind: "feature", Sensitive: marks[ticket]}
		_, err = f.s.Detail(f.planner, d)
		refused(err)
		d.Kind = kinds[ticket]
		r, err = f.s.Detail(f.planner, d)
		f.must(err)
		expects(r.Revision, want, kinds[ticket], marks[ticket])
		if ticket == "D" {
			f.start(ticket, r.Revision)
		}
	}
	kinds["T"], marks["T"] = "part", &no
	got, marked := map[string]string{}, map[string]*bool{}
	for _, k := range ask(t, f.p, (*work.Store).History).Tickets {
		got[k.Ticket], marked[k.Ticket] = k.Kind, k.Sensitive
	}
	if !reflect.DeepEqual(got, kinds) || !reflect.DeepEqual(marked, marks) {
		t.Fatal(got, marked)
	}
	for _, v := range []any{&work.PlannedTicket{}, &work.TicketDetail{}} {
		if json.Unmarshal([]byte(`{"ExpectedLines":-1}`), v) == nil {
			t.Fatal("a number below zero was accepted")
		}
	}
}

// The implementer gets exactly the files that the planner names, whichever kind
// of order it is, and a path that leads out of the repository is told to the
// planner, who can still correct it. No other test has files in an order of the planner.
func TestFilesReachTheOrder(t *testing.T) {
	f := producing(t)
	plan := f.plan(f.read, "read", "", "T")
	for _, d := range []work.TicketDetail{
		{Ticket: "T", Plans: []string{plan}},
		{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a"},
	} {
		d.Goal, d.Boundaries, d.Sources, d.Verification = "g", "b", "s", "v"
		for _, path := range []string{"/etc/hosts", "../notes", "docs/../../notes", ""} {
			d.Files = []string{"docs/page.md", path}
			if _, err := f.s.Detail(f.planner, d); err == nil || !strings.Contains(err.Error(), "from the root of the repository") {
				t.Fatal(d.Ticket, path, err)
			}
		}
		for _, files := range [][]string{nil, {"docs/page.md", "a..b"}} {
			d.Files = files
			r, err := f.s.Detail(f.planner, d)
			f.must(err)
			d.Previous = r.Revision
			raw, err := f.p.Revision(r.Revision)
			f.must(err)
			var o work.Order
			f.must(json.Unmarshal([]byte(raw), &o))
			if !slices.Equal(o.Files, files) || files == nil && strings.Contains(raw, "Files") {
				t.Fatal(raw)
			}
		}
	}
}

// allow writes the list of models into the project's settings.
func allow(t *testing.T, p project.Project, settings string) {
	t.Helper()
	dir, err := p.ExistingOperations()
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The user's charter says which models a project may use. An order that names
// another is refused before anything starts, and the planner is told the list.
// A field that this build does not know may be a condition, such as a maker,
// and must not be passed over, whatever its value.
func TestAnOrderNamesOnlyAnAllowedModel(t *testing.T) {
	f := producing(t)
	plan := f.plan(f.read, "read", "", "T")
	for _, d := range []work.TicketDetail{
		{Ticket: "T", Plans: []string{plan}},
		{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a"},
	} {
		d.Goal, d.Boundaries, d.Sources, d.Verification, d.Model, d.Effort = "g", "b", "s", "v", "small", "high"
		for settings, words := range map[string]string{
			`{}`: "allows []; use one of these, or give Model empty",
			`{"Models":[{"Model":"tiny"},{"Model":"middle","Sandbox":true}]}`:          `allows ["tiny" "middle"]; use one of these, or give Model empty`,
			`{"Models":[{"Model":"small","Maker":null,"Later":1,"Efforts":["huge"]}]}`: "This build does not know Efforts, Later, Maker at small in Models, so it does not allow that model. Use another one, or give Model empty.",
			`{"Models":[{"Model":"small","Maker":"m","Efforts":["xhigh","low"]}]}`:     "small builds here at xhigh, low. Use one of these, or give Effort empty.",
		} {
			allow(t, f.p, settings)
			if _, err := f.s.Detail(f.planner, d); err == nil || !strings.Contains(err.Error(), words) {
				t.Fatal(d.Ticket, settings, err)
			}
		}
		allow(t, f.p, `{"Models":[{"Model":"tiny","Efforts":[]},{"Model":"small","Maker":"m","Efforts":["low","high"]}]}`)
		for _, model := range []string{"", "small"} {
			d.Model = model
			r, err := f.s.Detail(f.planner, d)
			f.must(err)
			d.Previous = r.Revision
			raw, err := f.p.Revision(r.Revision)
			f.must(err)
			var o work.Order
			f.must(json.Unmarshal([]byte(raw), &o))
			if o.Model != model || model == "" && strings.Contains(raw, `"Model"`) {
				t.Fatal(raw)
			}
		}
	}
}

// An order that waits was often stored by an earlier build. Every other test
// starts what the same build stored, so none would notice that a build with one
// more field refuses all orders in line.
func TestAnOrderStartsAsItWasStored(t *testing.T) {
	f := producing(t)
	f.must(f.s.SetAllowance(f.p.Manager, "fixture", 1))
	revision := f.order(f.plan(f.read, "read", "", "T"), "T")
	text, err := f.p.Revision(revision)
	f.must(err)
	earlier := strings.Replace(text, `"Size":"small",`, "", 1)
	if earlier == text {
		t.Fatal("no size in", text)
	}
	stored, err := f.p.Retain(earlier)
	f.must(err)
	dir, err := f.p.Operations()
	f.must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	f.must(err)
	defer db.Close()
	for _, table := range []string{"ticket_details", "detail_waits"} {
		_, err = db.Exec(`UPDATE `+table+` SET revision=? WHERE revision=?`, stored, revision)
		f.must(err)
	}
	a, err := f.s.Take("T", stored)
	f.must(err)
	if a.Order.Goal != "test" || a.Order.Size != "" {
		t.Fatalf("not the stored order: %+v", a.Order)
	}
}

// Left out, the plans are those that an order has to name, also one that only
// borrows the ticket. A repeat after a later plan still gets its receipt, and a
// new version gets the later plan.
func TestAnOrderFindsItsPlans(t *testing.T) {
	f := producing(t)
	owner := f.plan(f.read, "read", "", "T")
	d := work.TicketDetail{Ticket: "T", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	covers := func(revision string, want ...string) {
		t.Helper()
		raw, err := f.p.Revision(revision)
		f.must(err)
		var o work.Order
		f.must(json.Unmarshal([]byte(raw), &o))
		var got []string
		for _, stage := range o.Planned.Coverage {
			got = append(got, stage.Plan)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatal("the order has the plans", got, "not", want)
		}
	}
	first, err := f.s.Detail(f.planner, d)
	f.must(err)
	covers(first.Revision, owner)
	f.must(f.s.AssignPlanning(work.Planner, f.edit))
	borrows, err := f.s.RecordPlan(f.planner, work.ImplementationPlan{PlanningRequest: f.edit, Sequence: "any", Verification: "show",
		Shared: []work.SharedCoverage{{Stage: "edit", Ticket: "T", Plan: owner}}})
	f.must(err)
	if again, err := f.s.Detail(f.planner, d); err != nil || again != first {
		t.Fatal("a repeat after a later plan got", again, err)
	}
	next, err := f.s.Ordered(first.Revision)
	f.must(err)
	next.Previous = first.Revision
	second, err := f.s.Detail(f.planner, next)
	f.must(err)
	covers(second.Revision, owner, borrows.Revision)
	d.Ticket = "nowhere"
	if _, err = f.s.Detail(f.planner, d); err == nil || !strings.Contains(err.Error(), "no plan in force has ticket nowhere") {
		t.Fatal(err)
	}
}

// A ticket whose first order had no design can come into a plan. Without
// Previous its planner must hear that this is missing, not that no plan has it.
func TestAnOrderSaysThatPreviousIsMissing(t *testing.T) {
	f := producing(t)
	d := work.TicketDetail{Ticket: "T", Goal: "g", Boundaries: "b", Sources: "s", Verification: "v"}
	direct := d
	lines, no := uint(5), false
	direct.Title, direct.Reason, direct.Acceptance, direct.Kind, direct.ExpectedLines, direct.Sensitive = "Repair", "a fault", "it works", "repair", &lines, &no
	first, err := f.s.Detail(f.planner, direct)
	f.must(err)
	if kept, err := f.s.Ordered(first.Revision); err != nil || !reflect.DeepEqual(kept, direct) {
		t.Fatal("without a plan the next version starts from", kept, err)
	}
	f.must(f.s.TakeBack(f.planner, work.Ended{Ticket: "T", Reason: "belongs to the design"}))
	refused := func(d work.TicketDetail, want string) {
		t.Helper()
		if _, err := f.s.Detail(f.planner, d); err == nil || err.Error() != want {
			t.Fatalf("got %v, want %s", err, want)
		}
	}
	none := "no plan in force has ticket %s; without a design it takes Title, Reason and Acceptance"
	refused(d, fmt.Sprintf(none, "T")) // still true
	f.plan(f.read, "read", "", "T")
	refused(d, "ticket T has an order already; give its revision as Previous. gui2 plan orders WORKSPACE shows it.")
	other := d
	other.Ticket = "nowhere"
	refused(other, fmt.Sprintf(none, "nowhere"))
	if shown := ask(t, f.p, (*work.Store).Orders); len(shown.Orders) != 0 {
		t.Fatal("a refusal put an order in line", shown.Orders)
	}
	d, err = f.s.Ordered(first.Revision) // as gui2 plan detail does
	f.must(err)
	d.Previous, d.Goal = first.Revision, "changed"
	second, err := f.s.Detail(f.planner, d)
	f.must(err)
	if again, err := f.s.Detail(f.planner, d); err != nil || again != second {
		t.Fatal("a repeat got", again, err)
	}
}
