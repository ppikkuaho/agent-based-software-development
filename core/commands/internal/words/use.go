package words

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"core/commands/internal/way"
	"core/housekeeping"
	"core/machines"
	"core/storage"
)

var _ = command("use", "core use                                       how the program stands: its version, each pause, what stays free of this Mac, the last copy\n"+
	"core use FOLDER                                brings the build in FOLDER into use, and waits until it is up or turned back", use)

// use is `core use` and `core use FOLDER`. While that one waits, it asks with `use
// wait FOLDER`, because the program that began the exchange does not see its end.
func use(p Parts, r way.Request) way.Answer {
	words := r.Words[1:]
	switch {
	case len(words) == 0:
		box := p.Machines.BoxStands() // before the act, because it starts a program
		return inOneAct(func(a *storage.Act, p Parts, _ caller, _ []string, _ string) (string, error) {
			return inFull(p.Housekeeping.Look(a), p.Machines.Free(a), box), nil
		})(p, r)
	case len(words) == 1 && words[0] != "":
		return exchange(p, r, words[0])
	case len(words) == 2 && words[0] == "wait":
		return exchanged(p, r, words[1])
	}
	return refused(r, errForm)
}

func exchange(p Parts, r way.Request, folder string) way.Answer {
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(r.Dir, folder)
	}
	answer := inOneAct(func(a *storage.Act, p Parts, _ caller, _ []string, _ string) (string, error) {
		return folder + " is coming into use", p.Housekeeping.Use(a, folder)
	})(p, r)
	if answer.Exit == 0 {
		answer.Ask = []string{"use", "wait", folder}
	}
	return answer
}

// exchanged looks once. The program that answers is the one before, the new one on
// trial, or the one that stays.
func exchanged(p Parts, r way.Request, folder string) way.Answer {
	var now housekeeping.Report
	p.Store.Act(func(a *storage.Act) error { now = p.Housekeeping.Look(a); return nil })
	switch {
	case now.Coming == folder:
		return way.Answer{Ask: []string{"use", "wait", folder}}
	case now.Coming != "": // somebody was faster than this question, and Failed is gone
		return refused(r, fmt.Errorf("%s is coming into use now, and what became of %s is not known any more.", now.Coming, folder))
	case now.Failed == folder:
		return refused(r, fmt.Errorf("%s did not come into use: %s\nThe one before goes on. %s", folder, now.Reason, this(now)))
	case now.Failed != "":
		return refused(r, fmt.Errorf("%s did not come into use, and what became of %s is not known any more.", now.Failed, folder))
	}
	return way.Answer{Text: folder + " is in use. " + this(now) + "\n" + p.Machines.BoxStands() + "\n"}
}

func inFull(r housekeeping.Report, free machines.Free, box string) string {
	said := []string{this(r)}
	for _, pause := range r.Pauses {
		said = append(said, paused(pause)+pause.Why)
	}
	said = append(said, staysFree(free), box)
	if r.Coming != "" {
		said = append(said, r.Coming+" is coming into use")
	}
	if r.Copy.Wanted && r.Copy.Made.IsZero() {
		said = append(said, "There is no good copy")
	} else if r.Copy.Wanted {
		said = append(said, "The last good copy is that of "+copied(r.Copy))
	}
	if r.Copy.Why != "" {
		said = append(said, "The last try to make a copy failed: "+r.Copy.Why)
	}
	if r.Failed != "" { // last, because the reason can be long
		said = append(said, r.Failed+" did not come into use: "+r.Reason)
	}
	return strings.Join(said, "\n")
}

// this is the program that answers.
func this(r housekeeping.Report) string {
	said := "This is " + r.Version
	if r.Commit != "" {
		said += ", built from " + r.Commit
	}
	return said
}

// copied is when the last good copy was made, with the hour if that is known.
func copied(c housekeeping.Copy) string {
	layout := "2 January"
	if c.Made.Local().Year() != time.Now().Year() {
		layout += " 2006"
	}
	if c.Hour {
		layout += ", 15:04"
	}
	return c.Made.Local().Format(layout)
}

// paused is what stands before the reason of a pause.
func paused(p housekeeping.Pause) string {
	by := ""
	if p.ByUser {
		by = "by the user "
	}
	return "Paused " + by + "since " + when(p.Since) + ", " + named(p.Project) + ": "
}

func pausedInOneLine(p housekeeping.Pause) string { return paused(p) + firstLine(p.Why) }

// staysFree names nobody if nobody is recorded: then an older version has set it, or nobody.
func staysFree(f machines.Free) string {
	said := fmt.Sprintf("%d percent of this Mac stay free", f.Percent)
	if f.By == "" {
		return said
	}
	if f.ByUser {
		f.By = "the user"
	}
	return said + ", set by " + f.By + " on " + when(f.Since)
}
