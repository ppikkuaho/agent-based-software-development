package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"gui2/internal/execution"
	"gui2/internal/figures"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const summaryUsage = "usage: gui2 summary WORKSPACE|--all [--by kind,size,model] [--since TIME [--until TIME]], or gui2 summary WORKSPACE --records"

// summary only reads.
func summary(args []string) error {
	flags := flag.NewFlagSet("summary", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // The error says it, with the usage.
	all, raw, division := flags.Bool("all", false, ""), flags.Bool("records", false, ""), flags.String("by", "", "")
	since, until := flags.String("since", "", ""), flags.String("until", "", "")
	var workspaces []string
	for {
		if err := flags.Parse(args); err != nil {
			return fmt.Errorf("%w\n%s", err, summaryUsage)
		}
		if flags.NArg() == 0 {
			break
		}
		workspaces, args = append(workspaces, flags.Arg(0)), flags.Args()[1:]
	}
	var by []string
	if *division != "" {
		by = strings.Split(*division, ",")
	}
	if *all == (len(workspaces) == 1) || len(workspaces) > 1 || *raw && (*all || by != nil || *since != "") || *since == "" && *until != "" {
		return errors.New(summaryUsage)
	}
	for i, b := range by {
		if !slices.Contains(figures.Divisions, b) || slices.Contains(by[:i], b) {
			return fmt.Errorf("--by %s: use %s, each at most once", *division, strings.Join(figures.Divisions, ", "))
		}
	}
	if *raw {
		return printRecords(workspaces[0])
	}
	from, to, err := span(*since, *until)
	if err != nil {
		return err
	}
	if !from.IsZero() {
		const form = "2006-01-02 15:04:05"
		fmt.Printf("From %s until %s\n\n", from.Local().Format(form), to.Local().Format(form))
	}
	if !*all {
		p, err := project.Open(workspaces[0])
		if err != nil {
			return err
		}
		return printFigures(p, by, from, to)
	}
	for p, err := range project.All() {
		if err == nil {
			fmt.Printf("%s, %s\n\n", p.Name, p.Workspace)
			err = printFigures(p, by, from, to)
		}
		if err != nil {
			fmt.Printf("Cannot be read: %v\n\n", err)
		}
	}
	return nil
}

// span ends now without until, or if that is still to come. It is zero without since.
func span(since, until string) (from, to time.Time, err error) {
	if since == "" {
		return from, to, nil
	}
	to = time.Now()
	if from, err = moment("--since", since); err != nil {
		return from, to, err
	}
	if until != "" {
		end, err := moment("--until", until)
		if err != nil {
			return from, to, err
		}
		if end.Before(to) {
			to = end
		}
	}
	if !from.Before(to) {
		return from, to, fmt.Errorf("the span has to begin before it ends, and before now: --since %s, until %s. %s", since, cmp.Or(until, "now"), timeForm)
	}
	return from, to, nil
}

const timeForm = `Write a time as "2026-12-24 15:04", 2026-12-24 for the beginning of that day, or 2026-12-24T15:04:05+01:00`

func moment(name, text string) (time.Time, error) {
	for _, form := range []string{"2006-01-02 15:04", time.DateOnly, time.RFC3339} {
		if t, err := time.ParseInLocation(form, text, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s %q cannot be read. %s", name, text, timeForm)
}

func printFigures(p project.Project, by []string, from, to time.Time) error {
	set, err := execution.ReadSettings(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) { // without production there are none
		return err
	}
	list, err := figures.Read(p, merging.Merger{Authority: set.Authority}, from, to) // New would record workers.
	if err != nil {
		return err
	}
	for _, f := range list {
		fmt.Printf("%d %s\n%s\n", f.Number, f.Name, f.Definition)
		for _, line := range f.Values(by) {
			fmt.Println("- " + line)
		}
		for _, m := range f.Missing {
			fmt.Println("Missing: " + m)
		}
		fmt.Println()
	}
	return nil
}

// records are what the records, journals and long tests hold about the work so
// far. The key figures can be checked against them. A time or number that is not
// known is left out or has the reason beside it. It is never 0.
type records struct {
	work.History
	Conversations []spent      // those of History, with their tokens
	Trials        []work.Trial // the runs of long tests
}

type spent struct {
	work.Conversation
	Usage   *sessions.Usage `json:",omitempty"`
	Missing string          `json:",omitempty"` // why there is no usage
}

func printRecords(workspace string) error {
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	s, err := work.Snapshot(p)
	if err != nil {
		return err
	}
	defer s.Close()
	var f records
	if f.History, err = s.History(); err != nil {
		return err
	}
	if f.Trials, err = s.Trials(); err != nil {
		return err
	}
	f.Conversations = []spent{measured(work.Conversation{Party: work.Party{Role: work.Manager}, Session: &p.Manager})}
	for _, c := range f.History.Conversations {
		f.Conversations = append(f.Conversations, measured(c))
	}
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	return e.Encode(f)
}

func measured(c work.Conversation) spent {
	m := spent{Conversation: c}
	if c.Session == nil {
		m.Missing = "its start was never confirmed"
		return m
	}
	u, err := sessions.ReadUsage(*c.Session)
	switch {
	case err != nil:
		m.Missing = err.Error()
	case u.Input == 0 && u.Unmeasured+u.Unreadable > 0:
		m.Missing = fmt.Sprintf("no usage is known: %d answers without a report of it, %d unreadable lines in the journal", u.Unmeasured, u.Unreadable)
	default:
		m.Usage = &u
	}
	return m
}
