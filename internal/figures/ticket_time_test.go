package figures

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/work"
)

// Protects: no minute of a ticket is lost or counted twice, a refused
// submission counts as the first one, and a wait gets a reason only if the
// records have it. A wrong reason would have the wrong place made faster.
func TestTicketTime(t *testing.T) {
	at := func(min float64) time.Time {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(min * float64(time.Minute)))
	}
	one, two := 1, 2
	f := facts{now: at(1000), changes: []work.ProductionChange{{When: at(100), Slots: &one}, {When: at(200), Paused: true, Slots: &one}, {When: at(230), Slots: &two}}}
	stage := work.StageRef{Stage: "read", Revision: "r"}
	order := func(from, to float64, requires ...string) work.OrderVersion {
		o := work.OrderVersion{Recorded: at(from), Requires: requires}
		if to > 0 {
			o.Ended = at(to)
		}
		return o
	}
	add := func(name string, started, submitted, merged float64, orders ...work.OrderVersion) *work.TicketHistory {
		f.Tickets = append(f.Tickets, work.TicketHistory{Ticket: name, Kind: "part", Merged: true, Completed: at(merged), Orders: orders,
			Attempts: []work.AttemptHistory{{Started: at(started), Submitted: at(submitted)}}})
		return &f.Tickets[len(f.Tickets)-1]
	}
	// Before the first change neither pauses nor places are known.
	add("early", 10, 150, 151, order(0, 0)).Stages = []work.StageRef{stage}
	// The place is taken until "early" is on main at 151, not only until it was
	// submitted at 150. Then nothing says why it waits.
	add("place", 152, 190, 195, order(140, 0))
	// The pause counts before the ticket, and the ticket before the place. The
	// first version waited for nothing, and between the two it was taken back.
	add("ticket", 250, 260, 290, order(196, 198), order(199, 0, "other"))
	f.Merges = []work.MergeHistory{{Ticket: "ticket", Submitted: at(255)}, {Ticket: "ticket", Submitted: at(260)}, {Submitted: at(1)}}
	add("other", 200, 235, 240, order(200, 0)).Kind = "repair"
	// Waits for a stage, then for a place. What the stage got later did not hold it up.
	o := order(145, 0)
	o.RequiresStages = []work.StageRef{stage}
	add("stage", 156, 157, 158, o)
	add("late", 300, 301, 302, order(300, 0)).Stages = []work.StageRef{stage}
	add("no order", 300, 301, 302)
	add("open", 300, 301, 302, order(300, 0)).Merged = false

	for name, want := range map[string]map[string]float64{
		"early":  {forUnknown: 10},
		"place":  {forPlace: 11, forUnknown: 1},
		"ticket": {forUnknown: 2 + 1 + 10, duringPause: 30, forTicket: 1 + 10},
		"stage":  {forTicket: 6, forUnknown: 1, forPlace: 4},
		"late":   {},
	} {
		k := f.Tickets[slices.IndexFunc(f.Tickets, func(k work.TicketHistory) bool { return k.Ticket == name })]
		got := f.waited(k)
		var sum time.Duration
		for reason, d := range got {
			sum += d
			if d.Minutes() != want[reason] {
				t.Errorf("%s: %s %v, want %v min", name, reason, d, want[reason])
			}
		}
		if len(got) != len(want) || sum != k.Attempts[0].Started.Sub(k.Orders[0].Recorded) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}

	r := ticketTime(f)
	for i := range r.values[0].rows {
		if v := r.values; math.Abs(v[0].rows[i].value-v[1].rows[i].value-v[2].rows[i].value-v[3].rows[i].value) > 1e-6 {
			t.Errorf("the parts of ticket %d do not add up", i)
		}
	}
	got := r.Values(nil)
	want := []string{
		"order to main: the middle 47.5 min, the slowest tenth from 151.0 min (cases: 6)",
		"order to start: the middle 10.5 min, the slowest tenth from 54.0 min (cases: 6)",
		"start to the first submission: the middle 20.0 min, the slowest tenth from 140.0 min (cases: 6)",
		"submission to main: the middle 3.0 min, the slowest tenth from 35.0 min (cases: 6)",
		"waited for a place: the middle 7.5 min (cases: 2)",
		"waited for another ticket: the middle 8.5 min (cases: 2)",
		"waited during a pause: the middle 30.0 min (cases: 1)",
		"waited, reason not known: the middle 5.5 min (cases: 4)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(r.Missing) != 2 || !strings.Contains(r.Missing[0], "1 merged") || !strings.Contains(r.Missing[1], "; 1 of") {
		t.Errorf("missing: %q", r.Missing)
	}
	if got := r.Values([]string{"kind"}); !slices.Contains(got, "order to main, repair: the middle 40.0 min (cases: 1)") {
		t.Errorf("by kind: %q", got)
	}
}
