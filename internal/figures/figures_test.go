package figures

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/work"
)

func made(kind string, lines uint, values ...float64) (rows []row) {
	for _, v := range values {
		r := row{value: v, kind: kind}
		if lines > 0 {
			r.lines = &lines
		}
		rows = append(rows, r)
	}
	return rows
}

// Protects: every figure is put together, divided and held back in the same
// way. A mistake here would be in all twelve, and each would look plausible.
func TestValuesOfRows(t *testing.T) {
	count := sumBy(func(rows []row) float64 { return float64(2 * len(rows)) })
	for _, c := range []struct {
		put  together
		rows []row
		want string
	}{
		{count, made("", 0, 1, 2, 3, 4, 5), "1.50 (cases: 5)"},
		{count, made("", 0, 3), "1.50 (cases: 1)"},
		{count, nil, "not known (cases: 0)"},
		{middle("min"), made("", 0, 9, 1, 3, 2), "the middle 2.5 min (cases: 4)"},
		{middle("min"), made("", 0, 9, 1, 3, 2, 4), "the middle 3.0 min, the slowest tenth from 9.0 min (cases: 5)"},
		{middle("min"), made("", 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20), "the middle 10.5 min, the slowest tenth from 19.0 min (cases: 20)"},
		{share, made("", 0, 1, 0, 1, 1), "(cases: 4)"},
		{share, made("", 0, 1, 0, 1, 1, 0), "60% (cases: 5)"},
	} {
		if got := show(c.put, c.rows); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}

	rows := slices.Concat(made("repair", 201, 1), made("", 0, 1), made("part", 200, 1, 0, 0, 0, 1), made("repair", 50, 1, 1), made("repair", 0, 1))
	f := Figure{divides: true, values: []value{{"good", rows, share}}}
	for by, want := range map[string]string{
		"": "good: 70% (cases: 10)",
		"kind,size": "good, part, up to 200 lines: 40% (cases: 5)\ngood, repair, up to 50 lines: (cases: 2)\ngood, repair, more than 200 lines: (cases: 1)\n" +
			"good, repair, not known: (cases: 1)\ngood, not known, not known: (cases: 1)",
		"model": "good, not known: 70% (cases: 10)",
	} {
		if got := strings.Join(f.Values(strings.FieldsFunc(by, func(r rune) bool { return r == ',' })), "\n"); got != want {
			t.Errorf("by %s:\n%s\nwant\n%s", by, got, want)
		}
	}
	f.divides = false
	if got := f.Values([]string{"kind"}); len(got) != 1 {
		t.Error("divided all the same", got)
	}
}

// Protects: a pause is not counted as time to work in, nor is what was merged
// when nobody recorded pauses. An implementer's time ends when it hands in.
func TestThroughput(t *testing.T) {
	at := func(h float64) time.Time {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(h * float64(time.Hour)))
	}
	f := facts{now: at(10), changes: []work.ProductionChange{{When: at(2)}, {When: at(4), Paused: true}, {When: at(8)}}}
	ticket := func(merged float64, attempts ...work.AttemptHistory) {
		k := work.TicketHistory{Merged: merged > 0, Attempts: attempts}
		if k.Merged {
			k.Completed = at(merged)
		}
		f.Tickets = append(f.Tickets, k)
	}
	ticket(1, work.AttemptHistory{Started: at(0), Submitted: at(1)})
	ticket(3, work.AttemptHistory{Started: at(1), Taken: at(2)}, work.AttemptHistory{Started: at(2), Submitted: at(3)})
	ticket(9, work.AttemptHistory{Started: at(3), Submitted: at(8.5)})
	ticket(0, work.AttemptHistory{Started: at(9)})
	ticket(0, work.AttemptHistory{Started: at(8)})
	f.Tickets[4].Withdrawn = at(8.5)
	r := throughput(f)
	want := []string{"for each hour not paused: 0.50 (cases: 2)", "for each hour that an implementer had a ticket: 0.30 (cases: 3)"}
	if got := r.Values(nil); !slices.Equal(got, want) || len(r.Missing) != 1 || !strings.Contains(r.Missing[0], "the 1 tickets") {
		t.Errorf("%q, %q", got, r.Missing)
	}
}
