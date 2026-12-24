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
		{perHour(20*time.Hour, 5*time.Hour), made("", 0, 1, 1, 1, 1, 1), "0.25, over 5.0 hours of the clock (cases: 5)"},
		{perHour(20*time.Hour, 5*time.Hour-time.Second), made("", 0, 1, 1, 1, 1, 1), "over 4.9 hours of the clock (cases: 5)"},
		{perHour(20*time.Hour, 5*time.Hour), made("", 0, 1, 1, 1, 1), "over 5.0 hours of the clock (cases: 4)"},
		{share, made("", 0, 1, 0, 1, 1, 0), "60% (cases: 5)"},
	} {
		if got := show(c.put, c.rows); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}

	rows := slices.Concat(made("repair", 201, 1), made("", 0, 1), made("part", 200, 1, 0, 0, 0, 1), made("repair", 50, 1, 1), made("repair", 0, 1))
	yes, no := true, false
	rows[0].sensitive, rows[1].sensitive, rows[2].sensitive = &yes, &no, &no
	f := Figure{divides: true, values: []value{{"good", rows, share}}}
	for by, want := range map[string]string{
		"": "good: 70% (cases: 10)",
		"kind,size": "good, part, up to 200 lines: 40% (cases: 5)\ngood, repair, up to 50 lines: (cases: 2)\ngood, repair, more than 200 lines: (cases: 1)\n" +
			"good, repair, not known: (cases: 1)\ngood, not known, not known: (cases: 1)",
		"model":     "good, not known: 70% (cases: 10)",
		"sensitive": "good, not sensitive: (cases: 2)\ngood, sensitive: (cases: 1)\ngood, not known: 57% (cases: 7)",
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

// Protects: neither a pause nor a time without work is counted as time to work
// in, but one in which the last planned ticket is at work is; nor what was merged
// when nobody recorded pauses. An implementer's time ends when its change is on main.
func TestThroughput(t *testing.T) {
	at := func(h float64) time.Time {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(h * float64(time.Hour)))
	}
	f := facts{now: at(20), changes: []work.ProductionChange{{When: at(2)}, {When: at(4), Paused: true}, {When: at(8)}},
		open: []work.Span{{From: at(5), To: at(6)}, {From: at(14), To: at(15)}}}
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
	ticket(0, work.AttemptHistory{Started: at(8)})
	f.Tickets[3].Withdrawn = at(10)
	ticket(16, work.AttemptHistory{Started: at(15)})
	ticket(17, work.AttemptHistory{Started: at(15)})
	ticket(17, work.AttemptHistory{Started: at(15)})
	r := throughput(f)
	want := []string{"for each hour not paused with work open: 0.71, over 7.0 hours of the clock (cases: 5)", // 2 to 4, 8 to 10, 14 to 17
		"for each hour that an implementer had a ticket: 0.38, over 8.0 hours of the clock (cases: 6)"} // 16 hours, of the clock 0 to 4, 8 to 10, 15 to 17
	if got := r.Values(nil); !slices.Equal(got, want) || len(r.Missing) != 1 || !strings.Contains(r.Missing[0], "the 1 tickets") {
		t.Errorf("%q, %q", got, r.Missing)
	}
}

// Protects: only a refusal that judged the ticket counts against it, and a fault
// is given to a ticket only if that ticket is known. A wrong count would make a
// model look better or worse than it is, and nobody could see it.
func TestQuality(t *testing.T) {
	var f facts
	ticket := func(name, stage string, change func(*work.TicketHistory)) {
		k := work.TicketHistory{Ticket: name, Kind: "part", Merged: true, Stages: []work.StageRef{{Stage: stage}}, Attempts: []work.AttemptHistory{{Number: 1}}}
		if change != nil {
			change(&k)
		}
		f.Tickets = append(f.Tickets, k)
	}
	try := func(name string, a work.MergeAnswer) {
		f.Merges = append(f.Merges, work.MergeHistory{Ticket: name, MergeAnswer: a})
	}
	refused := func(last string) work.MergeAnswer {
		return work.MergeAnswer{Outcome: work.NotMerged, Failed: []work.FailedCheck{{Last: last}}}
	}
	ticket("first", "alone", nil)
	ticket("conflict", "several", nil)
	try("conflict", work.MergeAnswer{Outcome: work.NotMerged, Conflicts: []string{"a.go"}})
	ticket("failed", "several", nil)
	try("failed", refused("--- FAIL: TestIt\n\nRan on srv1."))
	ticket("late", "several", func(k *work.TicketHistory) {
		k.Attempts = []work.AttemptHistory{{Number: 1, Taken: time.Now()}, {Number: 2}}
	})
	try("late", refused("The check did not end within 600 seconds.\nRan on srv1."))
	ticket("main", "several", nil)
	try("main", work.MergeAnswer{Outcome: work.StillWaits, Failed: []work.FailedCheck{{Last: "--- FAIL: TestMain"}}})
	ticket("earlier", "several", func(k *work.TicketHistory) {
		k.Attempts = []work.AttemptHistory{{Number: 1, Refused: true}, {Number: 2}}
	})
	for _, name := range []string{"first", "conflict", "failed", "late", "main", "earlier"} {
		try(name, work.MergeAnswer{Outcome: work.Merged})
	}
	repairs := func(k *work.TicketHistory) { k.Kind = "repair" }
	ticket("fix", "alone", func(k *work.TicketHistory) { repairs(k); k.Correction = true })
	ticket("direct", "own", func(k *work.TicketHistory) { repairs(k); k.FromTicket = "failed" })
	ticket("dropped", "alone", func(k *work.TicketHistory) { k.Merged, k.Withdrawn, k.FromTicket = false, time.Now(), "failed" })
	ticket("open", "own", func(k *work.TicketHistory) { k.Merged = false })
	try("open", refused("--- FAIL"))

	found := func(stage, from string, corrected bool) {
		f.Findings = append(f.Findings, work.FindingHistory{FindingProgress: work.FindingProgress{Stage: work.StageRef{Stage: stage}}, FromTicket: from, Corrected: corrected})
	}
	found("alone", "", true)       // of the only ticket that is neither a correction nor withdrawn
	found("several", "late", true) // named
	found("several", "", true)     // not known
	found("nothing", "", true)     // not known
	found("alone", "", false)      // dismissed

	r := quality(f)
	want := []string{"merged with the first submission: 62% (cases: 8)", "findings that led to a correction, for each merged ticket: 0.38 (cases: 8)",
		"given to a second implementer: 12% (cases: 8)"} // "earlier" had one implementer with two attempts
	if got := r.Values(nil); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	want = []string{"merged with the first submission, part: 50% (cases: 6)", "merged with the first submission, repair: (cases: 2)",
		"findings that led to a correction, for each merged ticket, part: 0.50 (cases: 6)", "findings that led to a correction, for each merged ticket, repair: 0.00 (cases: 2)",
		"given to a second implementer, part: 17% (cases: 6)", "given to a second implementer, repair: (cases: 2)"}
	if got := r.Values([]string{"kind"}); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if len(r.Missing) != 2 || !strings.Contains(r.Missing[1], "ticket not known: 2 findings") {
		t.Errorf("%q", r.Missing)
	}
}
