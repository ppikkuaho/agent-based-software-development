package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// summary prints what the records, journals and check results hold about the
// work so far. It only reads. What cannot be read is named, never counted as 0.
func summary(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	s, err := work.Snapshot(p)
	if err != nil {
		return err
	}
	defer s.Close()
	history, err := s.History()
	if err != nil {
		return err
	}
	page := summaryPage{name: p.Name, now: time.Now(), History: history}
	page.usage = []spent{spentBy(work.Conversation{Party: work.Party{Role: work.Manager}, Session: &p.Manager})}
	for _, c := range history.Conversations {
		page.usage = append(page.usage, spentBy(c))
	}
	dir, err := p.ExistingOperations()
	if err == nil {
		page.runs, page.unread = development.GoCheck{Runs: filepath.Join(dir, "runs")}.History()
	} else if !errors.Is(err, os.ErrNotExist) {
		page.unread = err
	}
	var text strings.Builder
	page.print(&text)
	_, err = io.WriteString(os.Stdout, text.String())
	return err
}

type summaryPage struct {
	work.History
	name   string
	now    time.Time
	usage  []spent
	runs   []development.Ran
	unread error // why there are no runs
}

func (p summaryPage) print(out io.Writer) {
	open := p.open()
	switch {
	case p.Began.IsZero():
		fmt.Fprintf(out, "%s\n\nProduction has not begun. Nothing was ordered, built or accepted.\n", p.name)
	case open:
		fmt.Fprintf(out, "%s    since %s, not finished; as of %s\n", p.name, p.day(p.Began), p.day(p.now))
	default:
		end := p.end()
		fmt.Fprintf(out, "%s    %s to %s (%s)\n", p.name, p.day(p.Began), p.clock(end), length(end.Sub(p.Began)))
	}
	if !p.Began.IsZero() {
		p.accepted(out)
		p.direction(out)
		p.tickets(out)
		p.reviews(out)
		p.again(out)
		p.waits(out)
		p.found(out)
	}
	p.tokens(out)
}

// open says that something planned or ordered is not closed yet. A ticket
// without a design is in no stage.
func (p summaryPage) open() bool {
	return len(p.Assignments) == 0 || p.Unordered > 0 ||
		slices.ContainsFunc(p.Assignments, func(a work.AssignmentProgress) bool { return a.State != work.Planned }) ||
		slices.ContainsFunc(p.Stages, func(s work.StageHistory) bool { return s.State != work.Closed }) ||
		slices.ContainsFunc(p.Tickets, func(t work.TicketHistory) bool { return !t.Merged && t.Withdrawn.IsZero() }) ||
		slices.ContainsFunc(p.Reviews, func(r work.ReviewHistory) bool { return r.Reported.IsZero() }) ||
		slices.ContainsFunc(p.Findings, func(f work.FindingHistory) bool { return f.State != "" })
}

// end is when the last of it was done.
func (p summaryPage) end() time.Time {
	times := []time.Time{p.Began}
	for _, s := range p.Stages {
		times = append(times, s.Ended)
	}
	for _, t := range p.Tickets {
		times = append(times, t.Completed, t.Withdrawn)
	}
	for _, r := range p.Reviews {
		times = append(times, r.Reported)
	}
	for _, f := range p.Findings {
		times = append(times, f.Last)
	}
	return slices.MaxFunc(times, time.Time.Compare)
}

func (p summaryPage) accepted(out io.Writer) {
	rows := [][]string{{"", "first start", "all merged", "accepted", "closed"}}
	accepted := 0
	for _, s := range p.Stages {
		name := s.Stage
		if s.Replaced {
			name += " (earlier design)"
		}
		if !s.Judged.IsZero() {
			accepted++
		}
		merged := p.clock(s.Merged)
		if s.Merged.IsZero() {
			merged = fmt.Sprintf("%d of %d", s.StageProgress.Merged, s.Tickets)
			if s.State != work.Planned && s.State != work.InWork {
				merged = "time missing"
			}
		}
		closed := p.clock(s.Ended)
		if s.State != work.Closed {
			closed = "not yet"
		}
		rows = append(rows, []string{name, or(p.clock(s.First), "not yet"), merged, or(p.clock(s.Judged), "not yet"), closed})
	}
	if len(p.Stages) == 0 {
		fmt.Fprint(out, "\nACCEPTED: nothing yet. No stage is planned.\n")
	} else {
		fmt.Fprintf(out, "\nACCEPTED: %d of %s\n", accepted, count(len(p.Stages), "stage"))
		table(out, rows)
	}
	for _, a := range p.Assignments {
		if len(a.Stages) == 0 {
			fmt.Fprintf(out, "  Design %q has no planned stages yet: %s.\n", a.Name, a.State)
		}
	}
}

func (p summaryPage) direction(out io.Writer) {
	rows := [][]string{{"", "work", "then until the manager's decision"}}
	add := func(what string, steps []work.Step, decided bool) {
		seen := map[string]int{}
		for _, s := range steps {
			name := what
			if s.Name != "" {
				name = fmt.Sprintf("%s %q", what, s.Name)
			}
			if seen[name]++; seen[name] > 1 {
				name = fmt.Sprintf("%s, version %d", name, seen[name])
			}
			worked := "start not stored"
			if !s.Unasked {
				worked = p.span(s.Started, s.Ended)
			}
			if s.Replaced && s.Ended.IsZero() {
				worked = "replaced by a later assignment"
			}
			wait := ""
			if decided && !s.Ended.IsZero() {
				wait = p.span(s.Ended, s.Decided)
				if s.Decided.IsZero() && s.Replaced {
					wait = "replaced before all of it was decided"
				}
			}
			rows = append(rows, []string{name, worked, wait})
		}
	}
	add("Architecture", p.Architectures, true)
	add("Design", p.Designs, true)
	add("Plan", p.Plans, false)
	fmt.Fprint(out, "\nARCHITECTURE, DESIGN AND PLAN\n")
	if len(rows) == 1 {
		fmt.Fprint(out, "  Not begun.\n")
		return
	}
	table(out, rows)
}

func (p summaryPage) tickets(out io.Writer) {
	fmt.Fprint(out, "\nTICKETS\n")
	rows := [][]string{{"", "order to start", "work", "merge", "attempts"}}
	for _, t := range p.Tickets {
		start, attempts := p.span(t.Ordered, time.Time{}), "not started"
		if len(t.Attempts) > 0 {
			start, attempts = p.span(t.Ordered, t.Attempts[0].Started), fmt.Sprint(len(t.Attempts))
		}
		row := []string{short(t.Title), start, "", "", attempts}
		if !t.Withdrawn.IsZero() {
			row[4] += ", withdrawn"
			if len(t.Attempts) == 0 {
				row[1] = ""
			}
		}
		if len(t.Attempts) == 1 {
			row[2], row[3] = p.attempt(t, t.Attempts[0])
		}
		rows = append(rows, row)
		if len(t.Stages) > 1 || t.Correction {
			var names []string
			for _, s := range t.Stages {
				names = append(names, fmt.Sprintf("%q", s.Stage))
			}
			what := "for "
			if t.Correction {
				what = "corrects a finding in "
			}
			rows = append(rows, []string{"    " + what + strings.Join(names, " and ")})
		}
		if len(t.Attempts) > 1 {
			for _, a := range t.Attempts {
				worked, merged := p.attempt(t, a)
				rows = append(rows, []string{fmt.Sprintf("    attempt %d", a.Number), "", worked, merged})
			}
		}
	}
	if len(rows) == 1 {
		fmt.Fprint(out, "  None was ordered yet.\n")
	} else {
		table(out, rows)
	}
	if p.Unordered > 0 {
		fmt.Fprintf(out, "  %s without an order yet.\n", count(p.Unordered, "planned ticket"))
	}
}

// attempt is the time from its start to its submission, and from there until
// it was merged or refused.
func (p summaryPage) attempt(t work.TicketHistory, a work.AttemptHistory) (worked, merged string) {
	stopped := !t.Withdrawn.IsZero()
	last := a.Number == t.Attempts[len(t.Attempts)-1].Number
	if a.Submitted.IsZero() {
		if !a.Taken.IsZero() {
			return p.span(a.Started, a.Taken), ""
		}
		if stopped {
			return p.span(a.Started, t.Withdrawn) + " until withdrawn", ""
		}
		return p.span(a.Started, time.Time{}), ""
	}
	worked = p.span(a.Started, a.Submitted)
	switch {
	case a.Failure != "":
		return worked, p.span(a.Submitted, a.Observed) + ", refused"
	case !a.Observed.IsZero():
		return worked, p.span(a.Submitted, a.Observed)
	case t.Merged && last:
		return worked, "time missing"
	case stopped:
		return worked, "withdrawn"
	}
	return worked, p.span(a.Submitted, time.Time{})
}

func (p summaryPage) reviews(out io.Writer) {
	rows := [][]string{{"", "work", "findings"}}
	for _, r := range p.Reviews {
		name := fmt.Sprintf("%s of %q", reviewName(r.Kind), r.Stage.Stage)
		switch {
		case r.Started.IsZero():
			rows = append(rows, []string{name, "not started", ""})
		case r.Reported.IsZero():
			rows = append(rows, []string{name, p.span(r.Started, time.Time{}), "no report yet"})
		default:
			rows = append(rows, []string{name, p.span(r.Started, r.Reported), fmt.Sprint(r.Findings)})
		}
	}
	for _, k := range p.Rechecks {
		rows = append(rows, []string{fmt.Sprintf("Recheck of %q", short(k.Correction)), p.span(k.Merged, k.Recorded), ""})
	}
	fmt.Fprint(out, "\nREVIEWS                      a recheck is timed from the merge of the correction\n")
	if len(rows) == 1 {
		fmt.Fprint(out, "  None was due yet.\n")
		return
	}
	table(out, rows)
}

func (p summaryPage) again(out io.Writer) {
	started, repeated, corrections, withdrawn := 0, 0, 0, 0
	for _, t := range p.Tickets {
		if len(t.Attempts) > 0 {
			started++
		}
		if len(t.Attempts) > 1 {
			repeated++
		}
		if t.Correction {
			corrections++
		}
		if !t.Withdrawn.IsZero() {
			withdrawn++
		}
	}
	architectures, designs := p.decided(work.Architecture)["return"], p.decided(work.Design)["return"]
	fmt.Fprintf(out, "\nDONE AGAIN\n  %d of %s needed another attempt. %s after a review. %d withdrawn.\n", repeated, count(started, "started ticket"), count(corrections, "correction"), withdrawn)
	fmt.Fprintf(out, "  The manager returned %s, and %s of an architecture.\n", count(designs, "design"), count(architectures, "assignment"))
	for _, t := range p.Tickets {
		if !t.Withdrawn.IsZero() {
			fmt.Fprintf(out, "  Withdrawn: %q: %s\n", short(t.Title), line(t.Why))
		}
	}
}

func (p summaryPage) decided(kind string) map[string]int {
	n := map[string]int{}
	for _, d := range p.Decisions {
		if d.Kind == kind {
			n[d.Decision]++
		}
	}
	return n
}

// waited adds up waits of one kind.
type waited struct {
	total          time.Duration
	ended, missing int
	open           []time.Time
}

func (w *waited) add(from, to time.Time, over bool) {
	switch {
	case !over && !from.IsZero():
		w.open = append(w.open, from)
	case from.IsZero() || to.IsZero():
		w.missing++
	default:
		w.total += to.Sub(from)
		if to.Sub(from).Round(time.Second) > 0 {
			w.ended++
		}
	}
}

func (p summaryPage) waited(w waited, one string) string {
	var parts []string
	if w.missing > 0 {
		parts = append(parts, fmt.Sprintf("at least %s in %s; the time of %d is missing", length(w.total), count(w.ended, one), w.missing))
	} else if w.ended > 0 {
		parts = append(parts, fmt.Sprintf("%s in %s", length(w.total), count(w.ended, one)))
	}
	if len(w.open) > 0 {
		parts = append(parts, fmt.Sprintf("%s still open, since %s", count(len(w.open), one), p.clock(slices.MinFunc(w.open, time.Time.Compare))))
	}
	return or(strings.Join(parts, "; "), "none")
}

func (p summaryPage) waits(out io.Writer) {
	var orders, answers, queue, returned, stages, findings waited
	for _, t := range p.Tickets {
		if len(t.Attempts) > 0 {
			orders.add(t.Ordered, t.Attempts[0].Started, true)
		} else if t.Withdrawn.IsZero() {
			orders.add(t.Ordered, time.Time{}, false)
		}
		for _, q := range t.Questions {
			answers.add(q.Asked, q.Answered, !q.Answered.IsZero())
		}
		for i, a := range t.Attempts {
			last := i == len(t.Attempts)-1
			gone := last && !t.Withdrawn.IsZero()
			if !a.Submitted.IsZero() && (!a.Offered.IsZero() || !gone) {
				queue.add(a.Submitted, a.Offered, !a.Offered.IsZero() || t.Merged)
			}
			if a.Failure != "" && !a.Taken.IsZero() {
				returned.add(a.Observed, a.Taken, true)
			} else if a.Failure != "" && !last {
				returned.add(a.Observed, t.Attempts[i+1].Started, true)
			} else if a.Failure != "" && !gone {
				returned.add(a.Observed, time.Time{}, false)
			}
		}
	}
	for _, s := range p.Stages {
		if !s.Judged.IsZero() || s.State == work.Ripe {
			stages.add(s.Merged, s.Judged, !s.Judged.IsZero())
		}
	}
	for _, f := range p.Findings {
		findings.add(f.Reported, f.Decided, !f.Decided.IsZero())
	}
	fmt.Fprint(out, "\nWHERE WORK WAITED\n")
	table(out, [][]string{
		{"Orders until their start", p.waited(orders, "ticket")},
		{"Answers to questions", p.waited(answers, "question")},
		{"From submission to the queue", p.waited(queue, "submission")},
		{"Refused merges until returned", p.waited(returned, "attempt")},
		{"Merged stages until judged", p.waited(stages, "stage")},
		{"Findings until a decision", p.waited(findings, "finding")},
	})
	fmt.Fprint(out, "  Why an order waited in the past is not stored. Pauses are not stored either: every time\n  on this page can contain one, and the time an agent waited.\n")
}

func (p summaryPage) found(out io.Writer) {
	fmt.Fprint(out, "\nWHAT EACH CHECK FOUND\n")
	if p.unread != nil {
		fmt.Fprintf(out, "  The results of the checks are missing: %v\n", p.unread)
	}
	var rows [][]string
	var worker, typed, queue []development.Ran
	known := map[string]bool{}
	for _, r := range p.runs {
		known[r.Run] = true
		switch {
		case r.Queue:
			queue = append(queue, r)
		case r.Typed:
			typed = append(typed, r)
		default:
			worker = append(worker, r)
		}
	}
	// A submission names its run, so a run that is gone does not go unnoticed.
	if p.unread == nil {
		for _, t := range p.Tickets {
			for _, a := range t.Attempts {
				if a.Run != "" && !known[a.Run] && !p.part(a.Run) {
					known[a.Run] = true
					worker = append(worker, development.Ran{Run: a.Run, Missing: "its folder is gone"})
				}
			}
		}
		// So does each outcome of the queue. A refusal names the part that failed,
		// so the link of a run that is gone can stand for the same check.
		outcome := map[string]bool{}
		for _, t := range p.Tickets {
			for _, a := range t.Attempts {
				outcome[a.Evidence] = strings.HasPrefix(a.Evidence, "run-")
			}
		}
		linked := 0
		for _, r := range queue {
			if r.Missing != "" && len(r.Checks) == 0 && !outcome[r.Run] {
				linked++
			}
		}
		for _, t := range p.Tickets {
			for _, a := range t.Attempts {
				if !outcome[a.Evidence] || known[a.Evidence] || p.part(a.Evidence) {
					continue
				}
				known[a.Evidence] = true
				if a.Failure != "" && linked > 0 {
					linked--
					continue
				}
				queue = append(queue, development.Ran{Run: a.Evidence, Queue: true, Missing: "its folder is gone"})
			}
		}
		rows = append(rows, tally("Implementers' checks", worker)...)
		if len(typed) > 0 {
			rows = append(rows, []string{"Commands they typed", outcomes(typed)})
		}
		rows = append(rows, tally("Checks before the merge", queue)...)
	}
	merged, refused, pending := 0, 0, 0
	for _, t := range p.Tickets {
		for i, a := range t.Attempts {
			switch {
			case a.Failure != "":
				refused++
			case t.Merged && i == len(t.Attempts)-1:
				merged++
			case !a.Offered.IsZero():
				pending++
			}
		}
	}
	queued := fmt.Sprintf("%d merged, %d refused", merged, refused)
	if pending > 0 {
		queued += fmt.Sprintf(", %d without an outcome yet", pending)
	}
	rows = append(rows, []string{"Merge queue", queued})
	for _, d := range []struct{ name, kind string }{{"Manager, architecture", work.Architecture}, {"Manager, design", work.Design}} {
		n := p.decided(d.kind)
		rows = append(rows, []string{d.name, fmt.Sprintf("%s: %d released, %d returned, %d held", count(n["release"]+n["return"]+n["hold"], "decision"), n["release"], n["return"], n["hold"])})
	}
	for _, kind := range []string{work.FunctionalQA, work.CodeReview} {
		reported, open, found := 0, 0, 0
		for _, r := range p.Reviews {
			if r.Kind != kind {
				continue
			}
			if r.Reported.IsZero() {
				open++
				continue
			}
			reported++
			found += r.Findings
		}
		text := fmt.Sprintf("%s, %s", count(reported, "review"), count(found, "finding"))
		if open > 0 {
			text += fmt.Sprintf("; %d more without a report yet", open)
		}
		rows = append(rows, []string{reviewName(kind), text})
	}
	met, unmet := 0, 0
	for _, k := range p.Rechecks {
		if k.Result == "met" {
			met++
		} else if k.Result != "" {
			unmet++
		}
	}
	text := fmt.Sprintf("%d met, %d not met", met, unmet)
	if n := len(p.Rechecks) - met - unmet; n > 0 {
		text += fmt.Sprintf(", %d not reported yet", n)
	}
	table(out, append(rows, []string{"Rechecks", text}))
	p.details(out, append(append(worker, typed...), queue...))
}

func (p summaryPage) part(run string) bool {
	return slices.ContainsFunc(p.runs, func(r development.Ran) bool {
		return slices.ContainsFunc(r.Checks, func(c development.RanCheck) bool { return c.Run == run })
	})
}

// details has one line for each returned design, refused merge, failed check of
// the queue, finding and missing result.
func (p summaryPage) details(out io.Writer, runs []development.Ran) {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	for _, d := range p.Decisions {
		if d.Decision == "return" {
			what := "Design"
			if d.Kind == work.Architecture {
				what = "Architecture, assignment"
			}
			add("%s %q returned: %s", what, d.Name, line(d.Reason))
		}
	}
	explained := map[string]bool{}
	for _, t := range p.Tickets {
		for _, a := range t.Attempts {
			if a.Failure == "" {
				continue
			}
			reason := line(a.Evidence)
			if strings.HasPrefix(a.Evidence, "run-") {
				reason = "the check has no stored result"
				for _, r := range p.runs {
					for _, c := range r.Checks {
						if c.Run == a.Evidence || r.Run == a.Evidence {
							explained[r.Run] = true
							if c.Outcome == "fail" {
								reason = c.Name + ": " + line(c.Why)
							}
						}
					}
				}
			}
			text := fmt.Sprintf("Merge refused: %q, attempt %d, %s: %s", short(t.Title), a.Number, strings.ReplaceAll(a.Failure, "-", " "), reason)
			if a.Cause != "" {
				text += ". Cause: " + line(a.Cause)
			}
			add("%s", text)
		}
	}
	for _, r := range runs {
		if r.Queue && r.Outcome == "fail" && !explained[r.Run] {
			add("Check before the merge failed at %s: %s", p.clock(r.Started), line(r.Why))
		}
	}
	for _, f := range p.Findings {
		add("%s of %q: %s", reviewName(f.Review), f.Stage.Stage, line(f.Condition))
		add("    %s", p.outcome(f))
	}
	for _, r := range runs {
		if r.Missing == "" {
			continue
		}
		who := "Check of an implementer"
		if r.Queue {
			who = "Check before the merge"
		} else if r.Typed {
			who = "Typed command"
		}
		began := "time missing"
		if !r.Started.IsZero() {
			began = "begun " + p.clock(r.Started)
		}
		add("Missing: %s, %s, %s: %s", who, r.Run, began, line(r.Missing))
	}
	if len(lines) > 0 {
		fmt.Fprintf(out, "\n  %s\n", strings.Join(lines, "\n  "))
	}
}

func (p summaryPage) outcome(f work.FindingHistory) string {
	if f.State != "" {
		text := "Open: " + f.State
		if f.Correction != "" {
			text += fmt.Sprintf(", %q", short(f.Correction))
		}
		return text + "."
	}
	switch f.Disposition {
	case "correct":
		return fmt.Sprintf("Corrected by %q and rechecked as met.", short(f.Correction))
	case "dismiss":
		return "Dismissed: " + line(f.Reason)
	case "defer":
		return "Deferred: " + line(f.Reason)
	}
	return "Closed: " + line(f.Reason)
}

// tally has the runs, and under them each check of runs with several names.
func tally(name string, runs []development.Ran) [][]string {
	var names []string
	parts := map[string][]development.Ran{}
	for _, r := range runs {
		for _, c := range r.Checks {
			if !slices.Contains(names, c.Name) {
				names = append(names, c.Name)
			}
			parts[c.Name] = append(parts[c.Name], development.Ran{Outcome: c.Outcome})
		}
	}
	if len(names) == 1 {
		return [][]string{{fmt.Sprintf("%s (%s)", name, names[0]), outcomes(runs)}}
	}
	rows := [][]string{{name, outcomes(runs)}}
	for _, n := range names {
		rows = append(rows, []string{"    " + n, outcomes(parts[n])})
	}
	return rows
}

func outcomes(runs []development.Ran) string {
	n := map[string]int{}
	for _, r := range runs {
		n[r.Outcome]++
	}
	if len(runs) == 0 {
		return "0 runs"
	}
	least := ""
	if n[""] > 0 {
		least = "at least "
	}
	text := fmt.Sprintf("%s: %s%d passed, %s%d failed, %s%d without a verdict", count(len(runs), "run"), least, n["pass"], least, n["fail"], least, len(runs)-n["pass"]-n["fail"]-n[""])
	if n[""] > 0 {
		text += fmt.Sprintf("; %d missing a result", n[""])
	}
	return text
}

// spent is the use of one conversation, or why it is not known.
type spent struct {
	work.Conversation
	sessions.Usage
	problem error
}

func spentBy(c work.Conversation) spent {
	s := spent{Conversation: c}
	if c.Session == nil {
		s.problem = errors.New("its start was never confirmed")
	} else {
		s.Usage, s.problem = sessions.ReadUsage(*c.Session)
	}
	return s
}

func (s spent) silent() bool { return errors.Is(s.problem, sessions.ErrNoAnswer) }

func (s spent) label() string {
	switch s.Role {
	case work.Implementer:
		return fmt.Sprintf("Ticket %q", short(s.About))
	case work.Designer:
		return fmt.Sprintf("Design %q", s.About)
	case work.Proposer:
		return fmt.Sprintf("Interface proposal %q", s.About)
	case work.FunctionalQA, work.CodeReview:
		return fmt.Sprintf("%s of %q", reviewName(s.Role), s.About)
	}
	return strings.ToUpper(s.Role[:1]) + s.Role[1:]
}

// usageRow adds up conversations. Anything missing marks the figures it belongs to.
func usageRow(name string, all []spent) []string {
	var sum sessions.Usage
	gone, silent := 0, 0
	for _, s := range all {
		if s.silent() {
			silent++
		} else if s.problem != nil {
			gone++
		}
		sum.Calls += s.Calls
		sum.Input += s.Input
		sum.Cached += s.Cached
		sum.Output += s.Output
		sum.Unmeasured += s.Unmeasured
		sum.Unreadable += s.Unreadable
	}
	if gone == len(all) || sum.Calls == 0 && gone > 0 {
		return []string{name, "missing", "missing", "missing", "missing"}
	}
	if silent == len(all) {
		return []string{name, "none yet", "", "", ""}
	}
	figure := func(n int64, missing bool) string {
		text := thousands(n)
		if missing {
			text = "at least " + text
		}
		return text
	}
	calls := gone+sum.Unreadable > 0
	tokens := calls || sum.Unmeasured > 0
	return []string{name, figure(int64(sum.Calls), calls), figure(sum.Input, tokens), figure(sum.Cached, tokens), figure(sum.Output, tokens)}
}

func (p summaryPage) tokens(out io.Writer) {
	rows := [][]string{{"", "calls", "input", "from cache", "output"}}
	single := slices.Clone(rows)
	kinds := []struct {
		name  string
		roles []string
	}{{"", []string{work.Manager}}, {"", []string{work.Coordinator}}, {"", []string{work.Architect}}, {"", []string{work.Planner}},
		{"interface proposal", []string{work.Proposer}}, {"design", []string{work.Designer}}, {"ticket", []string{work.Implementer}},
		{"review", []string{work.FunctionalQA, work.CodeReview}}}
	for _, k := range kinds {
		var group []spent
		for _, s := range p.usage {
			if slices.Contains(k.roles, s.Role) {
				group = append(group, s)
			}
		}
		switch {
		case len(group) == 0:
		case k.name == "":
			rows = append(rows, usageRow(group[0].label(), group))
		default:
			name := count(len(group), k.name)
			if k.name == "review" {
				name += " with their rechecks"
			}
			rows = append(rows, usageRow(name, group))
			for _, s := range group {
				single = append(single, usageRow(s.label(), []spent{s}))
			}
		}
	}
	fmt.Fprint(out, "\nTOKENS\n")
	table(out, right(append(rows, usageRow("Together", p.usage))))
	for _, s := range p.usage {
		var why []string
		if s.problem != nil && !s.silent() {
			why = append(why, s.problem.Error())
			if s.Session == nil && !s.Began.IsZero() {
				why = append(why, "begun "+p.clock(s.Began))
			}
		}
		if s.Unmeasured > 0 {
			why = append(why, count(s.Unmeasured, "answer")+" without reported usage")
		}
		if s.Unreadable > 0 {
			why = append(why, count(s.Unreadable, "line")+" of its journal cannot be read")
		}
		if len(why) > 0 {
			fmt.Fprintf(out, "  Missing: %s: %s\n", s.label(), strings.Join(why, "; "))
		}
	}
	fmt.Fprint(out, "  The input includes what came from the cache. Conversations that GUI 2 did not start are not\n  in it. The manager's figures include its work before production.\n")
	if len(single) > 1 {
		fmt.Fprintln(out)
		table(out, right(single))
	}
}

func reviewName(kind string) string {
	if kind == work.FunctionalQA {
		return "QA"
	}
	return "Code review"
}

// span is a duration only if both ends are known.
func (p summaryPage) span(from, to time.Time) string {
	switch {
	case from.IsZero():
		return "time missing"
	case to.IsZero():
		return "since " + p.clock(from)
	}
	return length(to.Sub(from))
}

func (p summaryPage) day(t time.Time) string { return t.Local().Format("2 January 2006, 15:04") }

// clock leaves the day out if the whole page is about one.
func (p summaryPage) clock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	first, last := p.Began, p.now
	if first.IsZero() {
		first = t
	}
	if !p.open() {
		last = p.end()
	}
	if first.Local().Format(time.DateOnly) == last.Local().Format(time.DateOnly) {
		return t.Local().Format("15:04")
	}
	return t.Local().Format("2 Jan 15:04")
}

func length(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min %d s", s/60, s%60)
	}
	return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
}

func count(n int, one string) string {
	if n != 1 {
		one += "s"
	}
	return fmt.Sprintf("%d %s", n, one)
}

func or(text, otherwise string) string { return cmp.Or(text, otherwise) }

func thousands(n int64) string {
	text := fmt.Sprint(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// line is a text from the records on one line, and not all of a long one.
func line(text string) string  { return cut(text, 240) }
func short(text string) string { return cut(text, 48) }

func cut(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return or(text, "text missing")
}

// right puts the figures of each column under each other.
func right(rows [][]string) [][]string {
	for i := range rows[0][1:] {
		width := 0
		for _, row := range rows {
			width = max(width, len(row[i+1]))
		}
		for _, row := range rows {
			row[i+1] = strings.Repeat(" ", width-len(row[i+1])) + row[i+1]
		}
	}
	return rows
}

// table aligns columns by their widest cell. A row of one cell takes no part.
func table(out io.Writer, rows [][]string) {
	var width []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(width) {
				width = append(width, 0)
			}
			if len(row) > 1 {
				width[i] = max(width[i], utf8.RuneCountInString(cell))
			}
		}
	}
	for _, row := range rows {
		text := " "
		for i, cell := range row {
			text += " " + cell + strings.Repeat(" ", 2+max(0, width[i]-utf8.RuneCountInString(cell)))
		}
		fmt.Fprintln(out, strings.TrimRight(text, " "))
	}
}
