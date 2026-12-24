// Package figures works out the key figures of a project from what others
// recorded. It only reads, and nobody else asks it.
//
// A figure is a function in a file of its own, which adds it. It gives rows
// and says how their values are put together. The rest is done here, once.
package figures

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

var all = map[int]func(facts) Figure{}

// add is called by the init of each figure's file, so that a new one changes
// no line that others change too.
func add(number int, figure func(facts) Figure) {
	if all[number] != nil {
		panic(fmt.Sprintf("two figures have the number %d", number))
	}
	all[number] = figure
}

type facts struct {
	work.History
	changes []work.ProductionChange
	now     time.Time // or the end of the span
	from    time.Time // the beginning of the span, else zero
	whole   *facts    // before the cut, nil without a span
	calls   []call
	heard   []heard
	records map[string][]time.Time                             // by session, when it recorded something or sent a message
	models  map[string]string                                  // of each ticket, what its first implementer used
	lost    []string                                           // what the journals do not say
	partly  map[string]bool                                    // the tickets of which not every call has a price
	main    func(file func(name string, content []byte)) error // the newest version
	open    []work.Span
	turns   []work.Span // of all agents, also outside of the span
	cutOff  []time.Time // the last sign of each turn of which the end is not known
	typed   []time.Time // texts to the manager
	trials  []trial
	changed func(version, commit string, file func(name string, lines int)) error // by a commit that this version of main has
}

type Figure struct {
	Number           int
	Name, Definition string
	Missing          []string
	divides          bool // by Divisions
	values           []value
	ofTickets        []value // what is divided instead of values, if not all of them belong to tickets
}

type value struct {
	name string
	rows []row
	put  together
}

// row is one case, a ticket or whatever the figure counts.
type row struct {
	value       float64
	kind, model string    // empty if not known
	lines       *uint     // expected
	sensitive   *bool     // nil if not known
	ticket      string    // figures fills in its model
	at          time.Time // of a loss of the cache
}

func ofTicket(t work.TicketHistory, value float64) row {
	return row{value: value, ticket: t.Ticket, kind: t.Kind, lines: t.ExpectedLines, sensitive: t.Sensitive}
}

// Read gives all figures of a project whose production has begun, or those that
// can be told for the span if from is not zero.
func Read(p project.Project, m merging.Merger, from, to time.Time) ([]Figure, error) {
	f := facts{now: time.Now(), main: m.Files, changed: m.Changed} // the time before the snapshot, whose missing tables begin with it
	s, err := work.Snapshot(p)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if f.History, err = s.History(); err != nil {
		return nil, err
	}
	if f.Began.IsZero() {
		return nil, errors.New("production has not begun")
	}
	if f.changes, err = s.ProductionChanges(); err != nil {
		return nil, err
	}
	if f.open, err = s.OpenWork(); err != nil {
		return nil, err
	}
	if f.records, err = s.Recorded(); err != nil {
		return nil, err
	}
	if f.trials, err = readTrials(s); err != nil {
		return nil, err
	}
	f.readCalls(p.Manager)
	f.cut(from, to)
	return f.figures(), nil
}

func (f facts) figures() (result []Figure) {
	for _, number := range slices.Sorted(maps.Keys(all)) {
		r := all[number](f)
		if r.Name == "" { // It has nothing to say about a span.
			continue
		}
		r.Number = number
		for _, v := range slices.Concat(r.values, r.ofTickets) {
			for i := range v.rows {
				if t := v.rows[i].ticket; t != "" {
					v.rows[i].model = f.models[t]
				}
			}
		}
		result = append(result, r)
	}
	return result
}

// Values has a line for each value and, if the figure can be divided, for each
// group of its rows. by is from Divisions.
func (f Figure) Values(by []string) (lines []string) {
	if !f.divides {
		by = nil
	}
	values := f.values
	if len(by) > 0 && f.ofTickets != nil {
		values = f.ofTickets
	}
	for _, v := range values {
		for _, g := range divide(v.rows, by) {
			lines = append(lines, strings.Join(append([]string{v.name}, g.names...), ", ")+": "+show(v.put, g.rows))
		}
	}
	return lines
}

const notKnown = "not known"

// In the order in which they are shown.
var sizes = []string{"up to 50 lines", "up to 200 lines", "more than 200 lines", notKnown}

func size(r row) string {
	switch {
	case r.lines == nil:
		return ""
	case *r.lines <= 50:
		return sizes[0]
	case *r.lines <= 200:
		return sizes[1]
	}
	return sizes[2]
}

func sensitive(r row) string {
	switch {
	case r.sensitive == nil:
		return ""
	case *r.sensitive:
		return "sensitive"
	}
	return "not sensitive"
}

var Divisions = []string{"kind", "size", "model", "sensitive"}

type group struct {
	names []string
	rows  []row
}

// divide gives one group with all rows if by is empty.
func divide(rows []row, by []string) []group {
	if len(by) == 0 {
		return []group{{rows: rows}}
	}
	var groups []group
	for _, r := range rows {
		of := map[string]string{"kind": r.kind, "size": size(r), "model": r.model, "sensitive": sensitive(r)}
		var names []string
		for _, b := range by {
			names = append(names, cmp.Or(of[b], notKnown))
		}
		i := slices.IndexFunc(groups, func(g group) bool { return slices.Equal(g.names, names) })
		if i < 0 {
			i, groups = len(groups), append(groups, group{names: names})
		}
		groups[i].rows = append(groups[i].rows, r)
	}
	slices.SortFunc(groups, func(a, b group) int {
		return slices.CompareFunc(a.names, b.names, func(a, b string) int {
			return cmp.Or(cmp.Compare(slices.Index(sizes, a), slices.Index(sizes, b)), cmp.Compare(a, b))
		})
	})
	return groups
}

// together puts the values of rows together. It gets at least one row, or none
// if few, and leaves out what says something about a part of them if few.
type together func(rows []row, few bool) string

// fewest is how many cases a share needs, and a rate by time cases and hours.
const fewest = 5

// show is the one place that says how many cases a number rests on, and that
// a few have no share.
func show(put together, rows []row) string {
	return strings.TrimSpace(fmt.Sprintf("%s (cases: %d)", put(rows, len(rows) < fewest), len(rows)))
}

// perHour is for every figure that divides by time. It says how long the clock
// ran without a pause meanwhile, and gives no rate for a short time. by can be
// longer than clock, as several implementers have an hour each.
func perHour(by, clock time.Duration) together {
	return func(rows []row, few bool) string {
		// Cut and not rounded, so that no 5.0 stands without a rate.
		over := fmt.Sprintf("over %.1f hours of the clock", clock.Truncate(6*time.Minute).Hours())
		if few || clock < fewest*time.Hour {
			return over
		}
		return sumBy(func([]row) float64 { return by.Hours() })(rows, few) + ", " + over
	}
}

// sumBy divides the sum by a number, which can depend on the rows of a group.
// If the number is a time, use perHour.
func sumBy(number func([]row) float64) together {
	return func(rows []row, _ bool) string {
		by := number(rows)
		if by <= 0 {
			return notKnown
		}
		var sum float64
		for _, r := range rows {
			sum += r.value
		}
		return fmt.Sprintf("%.2f", sum/by)
	}
}

// partOf is the share that the sum has in a whole.
func partOf(whole float64) together {
	return func(rows []row, few bool) string {
		if few {
			return ""
		}
		return sumBy(func([]row) float64 { return whole })(rows, few)
	}
}

// middle is the median, and where the slowest tenth begins.
func middle(unit string) together {
	return func(rows []row, few bool) string {
		if len(rows) == 0 {
			return notKnown
		}
		var v []float64
		for _, r := range rows {
			v = append(v, r.value)
		}
		slices.Sort(v)
		n := len(v)
		text := fmt.Sprintf("the middle %.1f %s", (v[(n-1)/2]+v[n/2])/2, unit)
		if !few {
			text += fmt.Sprintf(", the slowest tenth from %.1f %s", v[n*9/10], unit)
		}
		return text
	}
}

// share is that of the rows with a value other than 0.
func share(rows []row, few bool) string {
	if few {
		return ""
	}
	n := 0
	for _, r := range rows {
		if r.value != 0 {
			n++
		}
	}
	return fmt.Sprintf("%.0f%%", 100*float64(n)/float64(len(rows)))
}
