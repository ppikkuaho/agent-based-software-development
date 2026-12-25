package execution

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"gui2/internal/merging"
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
	case work.Assessable:
		return fmt.Sprintf("Everything planned for stage %s of design %s is on main, the last of it at %s. The stage is not accepted yet. gui2 prepared stage %s shows its criteria and evidence, gui2 assess %s records your judgment.", j.Subject, j.Design, j.Version, workspace, workspace)
	case work.Accepted:
		if len(j.ToCome) > 0 { // The owner's words.
			return fmt.Sprintf("The coordinator accepted stage %s of design %s at %s. Code review of that version starts now. QA starts once these small stages are accepted too: %s.", j.Subject, j.Design, j.Version, strings.Join(j.ToCome, ", "))
		}
		return fmt.Sprintf("The coordinator accepted stage %s of design %s at %s. QA and code review of that version start now.", j.Subject, j.Design, j.Version)
	case work.Findings:
		return fmt.Sprintf("%s reported %d findings. Read them with gui2 review read %s %s. gui2 review decide %s records what is to be done about each.", j.Subject, j.Number, workspace, j.Revision, workspace)
	case work.Referred:
		return fmt.Sprintf("The coordinator referred finding %d of %s to you. Read the report with gui2 review read %s %s, and the coordinator's reason with gui2 review decisions %s. gui2 review decide %s records your decision.", j.Number, j.Subject, workspace, j.Revision, workspace, workspace)
	case work.ToCorrect:
		return fmt.Sprintf("The manager decided that finding %d of %s is to be corrected. gui2 review decisions %s has the reason and the closing condition, gui2 review fix %s orders the correction.", j.Number, j.Subject, workspace, workspace)
	}
	return fmt.Sprintf("The reviewer checked the fix for finding %d of %s. Its closing condition is not met. Read the check with gui2 review read %s %s.", j.Number, j.Subject, workspace, j.Revision)
}

func wanted(d work.Demand, workspace string) string {
	return fmt.Sprintf("%d more orders are wanted from you. %d are ready, for %d slots. Planned tickets without a current order: %s. If nothing more can be prepared yet, record that with gui2 plan exhausted %s.", d.More, d.Ready, d.Slots, strings.Join(d.Unordered, ", "), workspace)
}

// taken has the owner's words (2026-12-24).
func taken(l work.Lost) string {
	return fmt.Sprintf("Ticket %s was taken from you: “%s”. Nothing more is needed on it.", l.Ticket, l.Reason)
}

func reminder(a work.Attempt) string {
	return fmt.Sprintf("You stopped, and ticket %s is still assigned to you. It ends with dev submit. If you need an answer first, ask with gui2 message and run dev wait. If you cannot go on, tell the coordinator why.", a.Ticket)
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

// cutOff has the owner's words (2026-12-24). A free lock does not prove that a
// command has stopped. What to do about it is the agent's to judge.
func cutOff(files []string) string {
	text := "Your process was stopped in the middle of your turn. Go on where you were."
	for _, file := range files {
		text += fmt.Sprintf(" A command was running, and it may still be. %s has its output so far.", file)
	}
	return text
}

// stoppedAgain has the owner's words for the error (2026-12-25). reason is empty
// if the last turn ended otherwise. A service can have written it, at any length.
func stoppedAgain(what, reason string, session project.Session) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if r := []rune(reason); len(r) > 300 {
		reason = string(r[:300]) + "…"
	}
	if reason != "" {
		reason = fmt.Sprintf(" Its last turn ended with an error: \"%s\".", reason)
	}
	return fmt.Sprintf("The agent on %s stopped again before it was finished.%s Nobody else has been started. %s", what, reason, transcript(session))
}

func unreachable(what, reason string) string {
	return fmt.Sprintf("Still assigned: %s. Its agent could not be reached: %s.", what, reason)
}

// noLongerAllowed ends without a point, as unreachable sets one.
func noLongerAllowed(model, maker string, why work.NotAllowed) string {
	if strings.HasPrefix(why.Reason, work.UnknownField) || strings.HasPrefix(why.Reason, work.OffTheList) {
		return why.Reason + " Give the ticket to another implementer with gui2 plan reassign"
	}
	if maker != "" {
		model += " of " + maker
	}
	return fmt.Sprintf(work.OffTheList+"%s. Give the ticket to another implementer with gui2 plan reassign, or allow the model again", model)
}

func notStarted(what string, err error) string {
	return fmt.Sprintf("%s could not be started: %s. Nothing is running for it. It is tried again every minute.", what, strings.TrimSuffix(err.Error(), "."))
}

// papersOnMain has the manager's words (message 2032).
func papersOnMain(maker string) string {
	return fmt.Sprintf("The project's own papers (.gui2) are committed on main and would go to %s. Take them out of main first, but copy the folder .gui2 to another place before: Git deletes it where main is checked out. Put it back afterwards and do not commit it.", maker)
}

// longFailed has the owner's words (2026-12-24). lastPass is empty if there is none.
func longFailed(t work.Trial, lastPass string, merges []string) string {
	before := "It has not passed before."
	if lastPass != "" {
		before = fmt.Sprintf("It last passed on %s; these merges lie between: %s.", lastPass, strings.Join(merges, ", "))
	}
	return fmt.Sprintf("The long test %s failed on %s. %s Its output: %s.", t.Test, t.Version, before, merging.Output(t))
}

// wasTurnedBack has the owner's words (2026-12-24).
func wasTurnedBack(b back) string {
	return fmt.Sprintf("Version %s could not start an agent and was turned back to %s. What it said: %s.", b.Version, b.to, b.file)
}

// cameIntoUse has the owner's words (2026-12-24). since is a recorded local time.
func cameIntoUse(since string, versions []string, now string) string {
	return fmt.Sprintf("Since %s these versions came into use: %s. The one in use now is %s. Tell the user.", since[:len(time.DateOnly)], strings.Join(versions, ", "), now)
}

// overBudget has the owner's words (2026-12-24). itself is nil
// if it is not known.
func overBudget(middle, budget float64, itself *float64) string {
	text := fmt.Sprintf("The last ten merges took %.0f seconds in the middle. The budget is %g seconds.", middle, budget)
	if itself != nil {
		text += fmt.Sprintf(" The merge itself took %.0f seconds in the middle; before that the changes waited in line.", *itself)
	}
	return text
}

// noCopy has the owner's words (2026-12-24).
func noCopy(made, said string) string {
	if said != "" {
		said = " The last attempt said: " + said + "."
	}
	return fmt.Sprintf("No second copy of the code and the records has been made since %s. It should be made every night on srv1.%s Tell the user.", made, said)
}

// mainFails has the owner's words (2026-12-24).
func mainFails(commit, check, output string) string {
	return fmt.Sprintf("Main at %s does not pass %s. Nothing is merged until a change makes it pass. The output: %s.", commit, check, output)
}

// reassign and standsStill have the owner's words (2026-12-24).
func reassign(workspace string) string {
	return fmt.Sprintf(" gui2 plan reassign %s gives the ticket to another implementer.", workspace)
}

func standsStill(open []work.Matter, workspace string, again bool) string {
	var names []string
	for _, m := range open[:min(10, len(open))] {
		names = append(names, m.Name)
	}
	list := strings.Join(names, ", ")
	if more := len(open) - len(names); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	told, settle := "", "Settle what is yours, and write to whoever has to settle the rest."
	if again {
		told, settle = " The coordinator has been told.", "Settle it, or ask the user if it waits for them."
	}
	return fmt.Sprintf("Nobody is working and nothing can start by itself, but this is open: %s.%s gui2 status %s shows what each waits for. %s", list, told, workspace, settle)
}

// everythingFinished has the owner's words (2026-12-24).
const everythingFinished = "Everything planned is finished: all of it is on main, every review is in, and every finding is decided. Tell the user what was made, what the reviews found and what was deferred."

func transcript(session project.Session) string {
	return "Its session is " + filepath.Join(session.Home, "sessions", session.ID) + "."
}
