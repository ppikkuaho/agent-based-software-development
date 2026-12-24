package work

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
)

func TestArchitectureReview(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := project.Session{Home: home, ID: "manager"}
	architect := project.Session{Home: home, ID: "architect"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("want %v; got %v", expected, err)
		}
	}
	p, err := project.Establish(manager, "test", filepath.Join(home, "workspace"))
	must(err)
	open := func() *Store { s, err := Open(p); must(err); t.Cleanup(func() { s.Close() }); return s }
	s := open()
	brief, err := p.Retain("project assignment")
	must(err)
	e, err := s.Begin(manager, Production{AssignmentRevision: brief, VerificationRef: "comparison", AuthorizationRef: "normal"})
	must(err)
	pin := func(text string) string { t.Helper(); ref, err := p.Retain(text); must(err); return ref }
	v1ref, v2ref := pin("v1"), pin("v2")
	o := ArchitectureOffer{Job: e.ArchitectureJob, Revision: v1ref, Trace: pin("trace1"), Rationale: pin("why1"), Assignments: []DesignAssignment{{ID: "edit", Basis: pin("edit-1")}, {ID: "read", Basis: pin("read-1")}}}
	want(s.offerArchitecture(architect, o), ErrAuthority)
	r, err := s.ReserveInitial(o.Job, t.TempDir())
	must(err)
	must(s.AttachInitial(r, architect))
	want(s.offerArchitecture(manager, o), ErrAuthority)
	if _, err = s.Detail(architect, TicketDetail{Ticket: "early"}); err == nil || !strings.Contains(err.Error(), "offer an architecture first") {
		t.Fatal("ordered a ticket that could not be reviewed:", err)
	}
	must(s.offerArchitecture(architect, o))
	must(open().offerArchitecture(architect, o))
	bad := o
	bad.Trace = "different"
	want(s.offerArchitecture(architect, bad), ErrChanged)
	if _, _, err = s.TakeDesign(v1ref, "read", "", t.TempDir()); err == nil {
		t.Fatal("started before review")
	}
	read := DesignReview{Revision: v1ref, Assignment: "read", Ref: pin("checked"), Decision: "release", Reason: "matches original reading requirement"}
	want(s.reviewDesign(architect, read), ErrAuthority)
	must(s.reviewDesign(manager, read))
	edit := DesignReview{Revision: v1ref, Assignment: "edit", Ref: "question", Decision: "hold", Reason: "missing conflict example"}
	must(s.reviewDesign(manager, edit))
	if _, _, err = s.TakeDesign(v1ref, "edit", edit.Ref, t.TempDir()); err == nil {
		t.Fatal("started held assignment")
	}
	returned := edit
	returned.Ref = pin(`{"Assignment":"edit","Decision":"return","Reason":"overwrites a concurrent edit"}`)
	returned.Decision = "return"
	returned.Reason = "overwrites a concurrent edit"
	want(s.reviewDesign(manager, returned), ErrStale)
	returned.Previous = edit.Ref
	must(s.reviewDesign(manager, returned))
	must(s.reviewDesign(manager, edit)) // lost reply cannot undo the return
	// Only the returned assignment goes back to the architect, as long as it
	// has not offered a new basis for it.
	owes := func(revision string) {
		t.Helper()
		owed, err := s.Owed()
		must(err)
		if revision == "" && len(owed) == 0 {
			return
		}
		if len(owed) != 1 || *owed[0].Session != architect || owed[0].Kind != Architecture || owed[0].Subject != "edit" || owed[0].Decision != returned.Ref || owed[0].Reason != returned.Reason {
			t.Fatal("owed", owed, "want", revision)
		}
	}
	owes(v1ref)
	// Dropping the original assignment or changing it temporarily must not
	// hide the unresolved return when the very same basis resurfaces.
	previous := v1ref
	for _, rev := range []string{"modified", "reverted", "removed", "restored"} {
		next := ArchitectureOffer{Job: o.Job, Revision: rev, Previous: previous, Trace: "trace-" + rev, Rationale: "why-" + rev, Assignments: o.Assignments}
		if rev == "modified" {
			next.Assignments = []DesignAssignment{{ID: "edit", Basis: "different"}, o.Assignments[1]}
		}
		if rev == "removed" {
			next.Assignments = o.Assignments[1:]
		}
		must(s.offerArchitecture(architect, next))
		previous = rev
		if rev == "removed" || rev == "modified" {
			continue
		}
		state, err := s.Architecture(rev)
		must(err)
		if state.Reviews["edit"] != returned || state.Reviews["read"] != read {
			t.Fatal("lost prior finding or unrelated release", state)
		}
	}
	owes(previous)
	// The manager can take a return back, and return it once more.
	release := DesignReview{Ref: pin(`{"Assignment":"edit","Decision":"release","Reason":"reread"}`), Revision: previous, Assignment: "edit", Previous: returned.Ref, Decision: "release", Reason: "reread"}
	must(s.reviewDesign(manager, release))
	owes("")
	original := returned
	returned.Ref, returned.Revision, returned.Previous = pin(`{"Assignment":"edit","Decision":"return","Reason":"after all"}`), previous, release.Ref
	must(s.reviewDesign(manager, returned))
	owes(previous)
	returned = original
	v2 := ArchitectureOffer{Job: o.Job, Revision: v2ref, Trace: pin("trace2"), Rationale: pin("why2"), Previous: previous, Assignments: []DesignAssignment{{ID: "edit", Basis: pin("edit-2")}, o.Assignments[1]}}
	must(s.offerArchitecture(architect, v2))
	owes("")
	must(s.offerArchitecture(architect, o))
	view, err := open().Architecture(v2ref)
	must(err)
	if !view.Current || len(view.Reviews) != 1 || view.Reviews["read"] != read {
		t.Fatal(view)
	}
	old, err := s.Architecture(v1ref)
	must(err)
	if old.Current || old.Reviews["edit"] != returned {
		t.Fatal(old)
	}
	fixed := DesignReview{Revision: v1ref, Assignment: "edit", Ref: pin("resolved"), Decision: "release", Reason: "retains proposal separately"}
	want(s.reviewDesign(manager, fixed), ErrStale)
	fixed.Revision = v2ref
	must(s.reviewDesign(manager, fixed))
	if _, _, err = s.TakeDesign(v1ref, "read", read.Ref, t.TempDir()); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	must(s.Pause(manager, true))
	_, _, err = s.TakeDesign(v2ref, "edit", fixed.Ref, t.TempDir())
	want(err, ErrPaused)
	must(s.Pause(manager, false))
	starts := func(n int) {
		t.Helper()
		due, err := s.Assign()
		must(err)
		if due = slices.DeleteFunc(due, func(f FirstStart) bool { return f.Kind != Design }); len(due) != n {
			t.Fatal("designers to start", due, "want", n)
		}
	}
	starts(2)
	type result struct {
		start DesignStart
		err   error
	}
	results := make(chan result, 2)
	other := open()
	for _, review := range []DesignReview{read, fixed} {
		go func() {
			start, _, err := other.TakeDesign(v2ref, review.Assignment, review.Ref, t.TempDir())
			results <- result{start, err}
		}()
	}
	one, two := <-results, <-results
	must(one.err)
	must(two.err)
	starts(0)
	_, _, err = other.TakeDesign(v2ref, one.start.ID, one.start.Review, t.TempDir())
	want(err, ErrReserved)
	active := func(v ArchitectureView, oneImpact, twoImpact bool) bool {
		return len(v.Active) == 2 && slices.Contains(v.Active, ActiveDesign{one.start, oneImpact}) && slices.Contains(v.Active, ActiveDesign{two.start, twoImpact})
	}
	v3 := ArchitectureOffer{Job: o.Job, Revision: "v3", Trace: "trace3", Rationale: "why3", Previous: v2ref, Assignments: []DesignAssignment{one.start.DesignAssignment}}
	must(s.offerArchitecture(architect, v3))
	view, err = s.Architecture("v3")
	must(err)
	if !active(view, false, true) {
		t.Fatal("unaffected assignment flagged, or a design under way missing", view)
	}
	v4 := ArchitectureOffer{Job: o.Job, Revision: "v4", Trace: "trace4", Rationale: "why4", Previous: "v3", Assignments: v2.Assignments}
	v4.Assignments = append([]DesignAssignment(nil), v4.Assignments...)
	for i, a := range v4.Assignments {
		if a.ID == one.start.ID {
			v4.Assignments[i].Basis = "changed"
		}
	}
	must(s.offerArchitecture(architect, v4))
	view, err = other.Architecture("v4")
	must(err)
	if len(view.Reviews) != 0 || !active(view, true, true) {
		t.Fatal("changed or reintroduced assignment inherited a release, or missing impact", view)
	}
	inv, err := Inspect(p)
	must(err)
	if inv.Architecture == nil || !active(*inv.Architecture, true, true) || inv.Architecture.Offer.Revision != "v4" {
		t.Fatal(inv)
	}
}
