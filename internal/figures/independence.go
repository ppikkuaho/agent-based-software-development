package figures

import (
	"fmt"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func independence(f facts) Figure {
	r := Figure{Number: 11, Name: "Independence",
		Definition: "Commits put on main from outside; texts that somebody typed to the manager; hours in which work was open, no pause was on and no agent had a turn.",
		Missing: []string{
			"whether somebody had to step in or wanted to",
			"changes made by hand to files outside GUI 2, which leave no trace",
		}}
	outside, recorded := 0, map[string]bool{}
	for _, m := range f.Merges {
		if m.Outcome == work.Merged {
			recorded[m.Ticket] = true
			if m.Ticket == "" {
				outside++
			}
		}
	}
	for _, t := range f.Tickets {
		if t.Merged && !recorded[t.Ticket] { // An earlier build merged it, and kept no list of what came to main.
			until := "now"
			if len(f.Merges) > 0 {
				until = f.Merges[0].Submitted.Local().Format("2006-01-02 15:04")
			}
			r.Missing = append(r.Missing, "commits from outside until "+until+", as merges were not recorded")
			break
		}
	}
	since := f.changes[0].When // Work writes the first with the table.
	r.Missing = append(r.Missing, "pauses before "+since.Local().Format("2006-01-02 15:04")+", so the hours leave out that time")
	if f.cutOff > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("when %d turns ended that were cut off, so each counts until its last call", f.cutOff))
	}
	for _, l := range f.lost {
		r.Missing = append(r.Missing, l+". Their turns and texts are missing here too")
	}

	var whole float64
	for _, s := range f.without(nil) {
		whole += s.value
	}
	count := func([]row, bool) string { return "" } // show adds the number of cases
	r.values = []value{
		{"commits put on main from outside", make([]row, outside), count},
		{"texts typed to the manager", make([]row, f.typed), count},
		{"hours in which nobody worked, a case is a time without a break", f.without(f.turns), func(rows []row, _ bool) string {
			if whole == 0 {
				return notKnown
			}
			return fmt.Sprintf("%s, of %.2f in which work was open and no pause was on", number(1)(rows, false), whole)
		}},
	}
	return r
}

// without has the hours of each time in which work was open, no pause was on
// and none of the turns went on. That is when figure 12 would find a free place
// if there were one place and every turn took it. So both figures mean the same
// by open work and by a pause.
func (f facts) without(turns []work.Span) []row {
	one := 1
	alone := facts{now: f.now, open: f.open}
	for _, c := range f.changes {
		c.Slots = &one
		alone.changes = append(alone.changes, c)
	}
	var taken work.TicketHistory
	for _, t := range turns {
		taken.Attempts = append(taken.Attempts, work.AttemptHistory{Started: t.From, Taken: t.To})
	}
	alone.Tickets = []work.TicketHistory{taken}
	return freePlaces(alone)
}

// addTurns takes the turns of a conversation from its journal.
func (f *facts) addTurns(ref project.Session, j sessions.Journal) {
	var from, last time.Time
	inTurn := false
	end := func(at time.Time) {
		if inTurn && !from.IsZero() {
			f.turns = append(f.turns, work.Span{From: from, To: at})
		}
		inTurn = false
	}
	cut := func() {
		if inTurn {
			f.cutOff++
			end(last)
		}
	}
	for _, e := range j.Events {
		if e.Kind == sessions.TurnBegan {
			cut()
			inTurn, from = true, time.Time{}
		}
		if !e.At.IsZero() {
			last = e.At
			if from.IsZero() {
				from = e.At
			}
		}
		if e.Kind == sessions.TurnEnded {
			end(last)
		}
	}
	if busy, err := sessions.HasProcess(ref); err == nil && busy {
		end(time.Time{}) // It goes on.
	}
	cut()
}
