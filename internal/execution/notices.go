package execution

import (
	"fmt"
	"path/filepath"
	"strings"

	"gui2/internal/development"
	"gui2/internal/project"
	"gui2/internal/work"
)

// Every text GUI 2 itself puts into a conversation is here. The owner decides
// the wording, as with the instructions. The first two and the sentence of
// ending were approved on 2026-12-24, the others not yet. Each is a fact and
// where to read more. An assignment and its reminder also say which command
// ends the work.

// SteeringEdited tells the manager which steering files somebody else edited,
// and at what local time.
func SteeringEdited(edits []project.Edit) string {
	names := map[string]string{"Charter": "charter", "CurrentWork": "current work list"}
	var told []string
	for _, e := range edits {
		told = append(told, fmt.Sprintf("The %s was edited at %s. You have not read the latest version.", names[e.File], e.Changed.Local().Format("15:04")))
	}
	return strings.Join(told, "\n")
}

// checkEnded tells an implementer that its background check has ended. The
// outcome is pass, fail or unavailable.
func checkEnded(b development.Begun) string {
	return fmt.Sprintf("Your check of %s has finished: %s. dev result %s shows it.", b.Revision, b.Outcome, b.Run)
}

func returned(t work.Attempt, l work.Landing, evidence string) string {
	return fmt.Sprintf("Ticket %s is yours again, as attempt %d. The last one was not merged: %s. The investigation found: “%s”. %s", t.Ticket, t.Number, l.Observation.Failure, l.Cause, evidence)
}

// ending says which command ends an assignment, in the owner's words
// (2026-12-24). It is empty for a role whose work no command ends. A first start
// names the kind of review, and Owed only that it is one.
func ending(o work.Owed, workspace string) string {
	var command string
	switch o.Kind {
	case work.Architecture, work.Design:
		command = o.Kind + " offer"
	case work.Planning:
		command = "plan record"
	case work.Review, work.FunctionalQA, work.CodeReview:
		command = "review record"
		if o.Decision != "" {
			command = "review recheck"
		}
	default:
		return ""
	}
	return fmt.Sprintf("It ends with gui2 %s %s.", command, workspace)
}

func assigned(o work.Owed, workspace string) string {
	if o.Kind == work.Review {
		return fmt.Sprintf("The fix for one of your findings is on main at %s. It was to be closed when: “%s”. gui2 review checkout %s with Decision %s gives you its order and a separate copy. Record your check with gui2 review recheck %s.", o.Subject, o.Reason, workspace, o.Decision, workspace)
	}
	if o.Kind != work.Planning {
		return fmt.Sprintf("The manager returned %s. The manager wrote: “%s”. The whole comparison: gui2 %s read %s %s. Your assignment is open again. %s", duty(o), o.Reason, o.Kind, workspace, o.Decision, ending(o, workspace))
	}
	read := fmt.Sprintf("gui2 plan show %s has the assignment, gui2 design read %s %s the design and gui2 architecture show %s the architecture. %s", workspace, workspace, o.Subject, workspace, ending(o, workspace))
	if o.Reason != "" {
		return fmt.Sprintf("Design %s was released again after your plan %s. Compare the two and record the plan again, changed or not. %s", o.Subject, o.Reason, read)
	}
	return fmt.Sprintf("Design %s was released for planning. %s", o.Subject, read)
}

func judgment(j work.Judgment, workspace string) string {
	switch j.Kind {
	case work.Architecture:
		decided := "Its design assignments keep their earlier decisions."
		if j.Subject != "" {
			decided = "Design assignments without a decision: " + j.Subject + "."
		}
		return fmt.Sprintf("An architecture was handed in: %s. %s Read it with gui2 architecture show %s.", j.Revision, decided, workspace)
	case work.Design:
		return fmt.Sprintf("A design for %s was handed in: %s. It is not released for planning yet. Read it with gui2 design read %s %s.", j.Subject, j.Revision, workspace, j.Revision)
	case work.Planning:
		order := "the first for its design"
		if j.Subject != "" {
			order = "replacing " + j.Subject
		}
		return fmt.Sprintf("A plan was recorded: %s, %s. Read it with gui2 plan read %s %s. Work does not wait for your review.", j.Revision, order, workspace, j.Revision)
	case work.Confirm:
		return fmt.Sprintf("The planner compared its plan with the design after the new release: %s. This still rests on the earlier release: %s. gui2 plan confirm %s lets it count.", j.Revision, j.Subject, workspace)
	case work.Assessable:
		return fmt.Sprintf("Everything planned for stage %s of design %s is on main, the last of it at %s. The stage is not accepted yet. gui2 prepared stage %s shows its criteria and evidence, gui2 assess %s records your judgment.", j.Subject, j.Design, j.Version, workspace, workspace)
	case work.Accepted:
		return fmt.Sprintf("The coordinator accepted stage %s of design %s at %s. QA and code review of that version start now.", j.Subject, j.Design, j.Version)
	case work.Unstaffed:
		return fmt.Sprintf("Orders are ready, but no implementer may start: the number of implementers is %s. gui2 production allowance %s sets it.", j.Subject, workspace)
	case work.Findings:
		return fmt.Sprintf("%s reported %d findings. Read them with gui2 review read %s %s. gui2 review decide %s records what is to be done about each.", j.Subject, j.Number, workspace, j.Revision, workspace)
	case work.Referred:
		return fmt.Sprintf("The coordinator referred finding %d of %s to you. Read the report with gui2 review read %s %s, and the coordinator's reason with gui2 review decisions %s. gui2 review decide %s records your decision.", j.Number, j.Subject, workspace, j.Revision, workspace, workspace)
	case work.ToCorrect:
		return fmt.Sprintf("The manager decided that finding %d of %s is to be corrected. gui2 review decisions %s has the reason and the closing condition, gui2 review fix %s orders the correction.", j.Number, j.Subject, workspace, workspace)
	}
	if j.Kind == work.Withdrawn {
		return fmt.Sprintf("The manager withdrew the fix for finding %d of %s after its design changed. gui2 review decide %s records what is to be done now.", j.Number, j.Subject, workspace)
	}
	return fmt.Sprintf("The reviewer checked the fix for finding %d of %s. Its closing condition is not met. Read the check with gui2 review read %s %s.", j.Number, j.Subject, workspace, j.Revision)
}

func wanted(d work.Demand, reserve int, workspace string) string {
	return fmt.Sprintf("%d more orders are wanted. %d are ready, for %d slots. Planned tickets without a current order: %s. If nothing more can be prepared yet, record that with gui2 plan exhausted %s.", reserve-d.Ready, d.Ready, d.Slots, strings.Join(d.Unordered, ", "), workspace)
}

func designChanged(a work.Affected, workspace string) string {
	return fmt.Sprintf("Ticket %s has started, and since then %s. It cannot be checked or landed, and a new plan for the design waits, until you decide whether it goes on as ordered or is withdrawn: gui2 plan keep %s or gui2 plan withdraw %s.", a.Ticket, a.Change, workspace, workspace)
}

func startedDecision(d work.StartedDecision) string {
	then := "Go on as ordered."
	if d.Decision == "withdraw" {
		then = "Ticket " + d.Ticket + " is withdrawn, and nothing more is needed on it."
	}
	return fmt.Sprintf("The design behind ticket %s changed after you started. The manager decided and wrote: “%s”. %s", d.Ticket, d.Reason, then)
}

func reminder(a work.Attempt) string {
	return fmt.Sprintf("You stopped, and ticket %s is still assigned to you. It ends with dev submit. If you need an answer first, ask with gui2 message and run dev wait with the message number. If you cannot go on, tell the coordinator why.", a.Ticket)
}

func roleReminder(o work.Owed, workspace string) string {
	return fmt.Sprintf("You stopped, and your assignment is still open: %s. %s If you need an answer first, ask with gui2 message. If you cannot go on, tell the coordinator why.", duty(o), ending(o, workspace))
}

func duty(o work.Owed) string {
	switch {
	case o.Subject == "":
		return "the " + o.Kind
	case o.Kind == work.Architecture:
		return "the design assignment " + o.Subject
	case o.Kind == work.Planning:
		return "the plan for design " + o.Subject
	case o.Kind == work.Review && o.Decision != "":
		return "the check of the fix at " + o.Subject
	}
	return "the " + o.Kind + " " + o.Subject
}

func cutOff(file string) string {
	return fmt.Sprintf("Your process was stopped while a command was running. The command may still be running. %s has its output so far.", file)
}

func stoppedAgain(what string, session project.Session) string {
	return fmt.Sprintf("The agent on %s stopped again before it was finished. Nobody else has been started. %s", what, transcript(session))
}

func unreachable(what, reason string) string {
	return fmt.Sprintf("Still assigned: %s. Its agent could not be reached: %s.", what, reason)
}

func notStarted(what string, err error, workspace string) string {
	return fmt.Sprintf("%s could not be started: %v. Nothing is running for it. It is tried again every minute while other work goes on, and at once with gui2 continue %s.", what, err, workspace)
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

func unattended(open []string, workspace string) string {
	return fmt.Sprintf("This is unfinished and nobody is working on it: %s. Production has not been restarted. gui2 prepared resume %s continues it.", strings.Join(open, ", "), workspace)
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
