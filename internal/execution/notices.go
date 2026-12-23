package execution

import (
	"fmt"
	"path/filepath"
	"strings"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Every text GUI 2 itself puts into a conversation is here. The owner decides
// the wording, as with the instructions (not approved yet, 2026-12-23). Each is
// a fact and where to read more. Only the reminder says how to end the work.

func returned(t work.Attempt, l work.Landing, evidence string) string {
	return fmt.Sprintf("Ticket %s is yours again, as attempt %d. The last one was not merged: %s. The investigation found: “%s”. %s", t.Ticket, t.Number, l.Observation.Failure, l.Cause, evidence)
}

func reminder(a work.Attempt) string {
	return fmt.Sprintf("You stopped, and ticket %s is still assigned to you. It ends with dev submit. If you need an answer first, ask with gui2 message and run dev wait with the message number. If you cannot go on, tell the coordinator why.", a.Ticket)
}

func stoppedAgain(a work.Attempt, session project.Session) string {
	return fmt.Sprintf("The worker on ticket %s, attempt %d, stopped again without submitting or waiting for an answer. Nobody else has been started. %s", a.Ticket, a.Number, transcript(session))
}

func unreachable(a work.Attempt, reason string) string {
	return fmt.Sprintf("Ticket %s, attempt %d, is still assigned, but its worker could not be reached: %s. Nothing is running for it.", a.Ticket, a.Number, reason)
}

func notStarted(ticket string, err error) string {
	return fmt.Sprintf("Ticket %s could not be started: %v. Nothing is running for it.", ticket, err)
}

func notMerged(a work.Attempt, failure, evidence string) string {
	return fmt.Sprintf("Ticket %s, attempt %d, was not merged: %s. Nothing was published. %s gui2 coordinate --help says how to return it to its implementer.", a.Ticket, a.Number, failure, evidence)
}

func notOffered(a work.Attempt, err error) string {
	return fmt.Sprintf("Ticket %s, attempt %d, is submitted, but its landing could not be started: %v. It is tried again every minute.", a.Ticket, a.Number, err)
}

func unconfirmed(a work.Attempt, err error, workspace string) string {
	return fmt.Sprintf("The merge of ticket %s, attempt %d, could not be confirmed: %v. It may or may not be on main, and it will not be repeated. gui2 continue %s checks again.", a.Ticket, a.Number, err, workspace)
}

func unattended(open []string) string {
	return fmt.Sprintf("These tickets are unfinished and nobody is working on them: %s. Production has not been restarted. gui2 prepared resume continues it.", strings.Join(open, ", "))
}

func transcript(session project.Session) string {
	return "Its session is " + filepath.Join(session.Home, "sessions", session.ID) + "."
}

// evidence points at the full check run, or gives the queue's own reason.
func evidence(dir string, o work.Observation) string {
	if o.Failure == "combined-check" {
		return "The evidence is in " + filepath.Join(dir, "runs", o.Evidence) + "."
	}
	return "The evidence: " + o.Evidence
}
