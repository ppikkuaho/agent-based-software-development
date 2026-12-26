package words

import (
	"strings"
	"time"

	"core/housekeeping"
	"core/storage"
)

var _ = command("use", "core use                                       how the program stands: its version, a pause, the last copy", inOneAct(use))

func use(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	if len(words) != 0 {
		return "", errForm
	}
	r := p.Housekeeping.Look(a)
	said := []string{"This is " + r.Version}
	if r.Commit != "" {
		said[0] += ", built from " + r.Commit
	}
	if r.Paused {
		said = append(said, paused(r)+r.Why)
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
	return strings.Join(said, "\n"), nil
}

// paused is what stands before the reason of a pause.
func paused(r housekeeping.Report) string { return "Paused since " + when(r.Since) + ": " }
