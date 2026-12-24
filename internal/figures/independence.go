package figures

import (
	"fmt"
	"slices"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func init() { add(11, independence) }

func independence(f facts) Figure {
	r := Figure{Name: "Independence",
		Definition: "Commits put on main from outside; texts that somebody typed to the manager; hours in which work was open, no pause was on and no agent had a turn.",
		Missing: []string{
			"whether somebody had to step in or wanted to",
			"changes made by hand to files outside GUI 2, which leave no trace",
		}}
	outside, unclear, recorded := 0, 0, map[string]bool{}
	told, last := false, time.Time{} // An agent in who shows that its build told agents from outsiders.
	for _, m := range f.Merges {
		told = told || m.Ticket == "" && m.Who != work.Outside
		if m.Outcome == work.Merged {
			recorded[m.Ticket] = true
			if m.Ticket == "" && m.Who == work.Outside && told {
				outside++
			} else if m.Ticket == "" && m.Who == work.Outside {
				unclear, last = unclear+1, m.Submitted
			}
		}
	}
	if unclear > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("whether %d commits without a ticket until %s are from outside or from an agent of the project, as nothing shows that this was recorded yet", unclear, last.Local().Format("2006-01-02 15:04")))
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
		r.Missing = append(r.Missing, fmt.Sprintf("when %d turns ended that were cut off, so each counts until the last sign of it", f.cutOff))
	}
	for _, l := range f.lost {
		r.Missing = append(r.Missing, l+". Their turns and texts are missing here too")
	}

	idle, open := f.idle()
	count := func([]row, bool) string { return "" } // show adds the number of cases
	r.values = []value{
		{"commits put on main from outside", make([]row, outside), func([]row, bool) string {
			if !told && unclear > 0 {
				return notKnown
			}
			return ""
		}},
		{"texts typed to the manager", make([]row, f.typed), count},
		{"hours in which no agent had a turn, a case is a time without a break", idle, func(rows []row, _ bool) string {
			if open == 0 {
				return notKnown
			}
			return fmt.Sprintf("%s, of %.2f in which work was open and no pause was on", number(1)(rows, false), open.Hours())
		}},
	}
	return r
}

// idle has the hours of each time in which work was open as figure 3 takes it,
// no pause was on and no agent had a turn, and how long it was open in all.
func (f facts) idle() (rows []row, open time.Duration) {
	slices.SortFunc(f.turns, func(a, b work.Span) int { return a.From.Compare(b.From) })
	var last time.Time // when the latest row ended
	add := func(from, to time.Time) {
		if !from.Equal(last) {
			rows = append(rows, row{})
		}
		rows[len(rows)-1].value += to.Sub(from).Hours()
		last = to
	}
	for _, s := range f.stretches() {
		if s.paused || s.held+s.open == 0 || s.from.Before(f.changes[0].When) {
			continue
		}
		open += s.to.Sub(s.from)
		at := s.from // Until then it is known whether an agent had a turn.
		for _, t := range f.turns {
			if !t.From.Before(s.to) {
				break
			}
			if t.From.After(at) {
				add(at, t.From)
			}
			if t.To.IsZero() {
				at = s.to
			} else if t.To.After(at) {
				at = t.To
			}
		}
		if at.Before(s.to) {
			add(at, s.to)
		}
	}
	return rows, open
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
