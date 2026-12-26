package words

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"core/commands/internal/way"
	"core/housekeeping"
	"core/storage"
)

var _ = command("use", "core use                                       how the program stands: its version, each pause, the last copy\n"+
	"core use FOLDER                                brings the build in FOLDER into use, and waits until it is up or turned back", use)

// use is `core use` and `core use FOLDER`. While that one waits, it asks with `use
// wait FOLDER`, because the program that began the exchange does not see its end.
func use(p Parts, r way.Request) way.Answer {
	words := r.Words[1:]
	switch {
	case len(words) == 0:
		return inOneAct(standing)(p, r)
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
	}
	return way.Answer{Text: folder + " is in use. " + this(now) + "\n"}
}

func standing(a *storage.Act, p Parts, _ caller, _ []string, _ string) (string, error) {
	return inFull(p.Housekeeping.Look(a)), nil
}

func inFull(r housekeeping.Report) string {
	said := []string{this(r)}
	for _, pause := range r.Pauses {
		said = append(said, paused(pause)+pause.Why)
	}
	if r.Coming != "" {
		said = append(said, r.Coming+" is coming into use")
	}
	if r.Copied.IsZero() {
		said = append(said, "There is no good copy")
	} else {
		said = append(said, "The last good copy is that of "+r.Copied.Format(time.DateOnly))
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

// paused is what stands before the reason of a pause.
func paused(p housekeeping.Pause) string {
	return "Paused since " + when(p.Since) + ", " + named(p.Project) + ": "
}
