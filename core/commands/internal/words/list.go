package words

import (
	"fmt"
	"strings"

	"core/commands/internal/way"
	"core/housekeeping"
	"core/storage"
	"core/tracker"
)

var _ = command("list", "core list", inOneAct(list))

func list(a *storage.Act, p Parts, by caller, words []string, _ string) (string, error) {
	if len(words) != 0 {
		return "", errForm
	}
	return listed(pausesOf(a, p, by.project), p.Housekeeping.Look(a).Copy, p.Tracker.List(a, by.project)), nil
}

func listed(pauses []housekeeping.Pause, c housekeeping.Copy, items []tracker.Item) string {
	var lines []string
	for _, pause := range pauses {
		lines = append(lines, pausedInOneLine(pause))
	}
	if c.Late {
		lines = append(lines, late(c))
	}
	for _, i := range items {
		lines = append(lines, inOneLine(i))
	}
	if len(items) == 0 {
		lines = append(lines, "Nothing is open.")
	}
	return strings.Join(lines, "\n")
}

// late says since when there is no nightly copy, and the last line of the reason:
// before it ssh may have warned of something else.
func late(c housekeeping.Copy) string {
	said := "There has never been a nightly copy"
	if !c.Made.IsZero() {
		said = "No nightly copy since " + copied(c)
	}
	why := strings.TrimSpace(c.Why)
	if why == "" {
		return said + "."
	}
	return said + ": " + why[strings.LastIndex(why, "\n")+1:]
}

var _ = command("read", "core read N|NAME [version N]", read)

func read(p Parts, r way.Request) way.Answer {
	if len(r.Words) == 2 && parseNumber(r.Words[1]) != 0 {
		return inOneAct(readNumber)(p, r)
	}
	return withNote(readText)(p, r)
}

func readNumber(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	n := parseNumber(words[0])
	found, ok := lookUp(a, p, n)
	switch {
	case !ok:
		return "", fmt.Errorf("There is no %d.", n)
	case found.Item != nil:
		return itemInFull(*found.Item), nil
	case found.Change != nil:
		return changeInFull(n, *found.Change), nil
	}
	return runInFull(n, *found.Run), nil
}
