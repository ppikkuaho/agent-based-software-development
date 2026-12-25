package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func main() {
	err := sessions.ThroughDoor("gui2", os.Args[1:])
	if err == nil {
		err = run(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gui2:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	const usage = `usage: gui2 start                      explore in a new Freehand terminal
       gui2 resume [--] WORKSPACE      return to the project's manager and let production go on, unless it is
                                       paused; closing the window leaves the manager running
       gui2 stop [--] WORKSPACE        stop that manager until you resume it; production is unaffected
       gui2 establish [--] WORKSPACE   bind this Freehand conversation and prepare drafts
       gui2 open [--] WORKSPACE        show the association and record paths without starting a session
       gui2 status WORKSPACE           how the project stands: progress, what is under way, what waits and why, open findings
                                       and whose decision is needed; works in any terminal and changes nothing
       gui2 summary WORKSPACE [--by kind,size,model,sensitive] [--since TIME [--until TIME]]
                                       the key figures: each with its definition, its values and what is missing; --by divides those
                                       that can be divided, by one of these words or several; nothing is changed.
                                       --since takes only what happened from then until now, or until --until, and leaves out what
                                       cannot be told for a span; TIME is "2026-12-24 15:04", in local time
       gui2 summary --all [...]        the same for every project
       gui2 summary WORKSPACE --records
                                       what is recorded, as one JSON object, to check the figures against: the history, the tokens
                                       of each conversation, each change handed in for main and the runs of long tests; nothing is
                                       added up, and what is not known is left out or has the reason
       gui2 prepared --help             pause, resume and inspect production
       gui2 production --help           bound manager assignment and authorized entry
       gui2 continue WORKSPACE          look again for work to start or merge; every recorded change does this too
       gui2 submit WORKSPACE REVISION  put a commit without a ticket on main, the same way as dev submit, also during a pause
       gui2 merge WORKSPACE            merge what was submitted; this starts by itself
       gui2 long WORKSPACE             run the long tests that are due on the newest main; this starts by itself
       gui2 architecture --help         private architecture offer, review and retrieval
       gui2 design --help               private functional design handoff
       gui2 plan --help                 private implementation planning
       gui2 first WORKSPACE TICKET...  from the coordinator: these tickets start first, in this order, all others by age. A new list
                                       replaces the old one. One that cannot start yet holds up nobody and takes its place when it
                                       can. The answer has the line as it now is, and the names that have no order yet
       gui2 message --help              write to another conversation of the project
       gui2 assess --help               private coordinator assessment
       gui2 review --help               private independent review jobs and reports

Every command that takes an object on stdin takes it as JSON, beginning with {, or as plain text without any escaping:
  ## Goal
  Any text, with "quotes", \ and line breaks, up to the next line that begins with "## " and a name.
  ### A heading inside a text has three #
  ## Files
  docs/one.md
  docs/two.md
  ## Sensitive
  true
A text is taken as it is, without empty lines at both ends. A list of texts has one on each line,
or is a JSON list such as ["docs/one.md", "docs/two.md"]. Everything else is JSON,
such as true, 120 or a list of objects. An unknown name, a name given twice and text before the first name are refused.`
	if len(args) > 1 && slices.Contains(args, "--help") {
		args = []string{args[0], "--help"} // Agents ask at the action they need.
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "message" {
		return message(args[1:])
	}
	if args[0] == "session-input" && len(args) == 1 {
		return sessionInput((*work.Store).Accept, (*work.Store).Pending)
	}
	if args[0] == "session-wake" && len(args) == 1 {
		return sessionInput((*work.Store).Accept, (*work.Store).Wakes)
	}
	if args[0] == "session-return" && len(args) == 1 {
		return sessionInput((*work.Store).GiveBack, (*work.Store).Pending)
	}
	if args[0] == "session-turn" && len(args) == 3 {
		p, err := project.Open(args[1])
		if err != nil {
			return err
		}
		return execution.Receive(p, args[2])
	}
	// watch, job and ticket are the processes that continue starts.
	if (args[0] == "continue" || args[0] == "watch") && len(args) == 2 || (args[0] == "job" || args[0] == "ticket") && len(args) == 3 {
		p, err := project.Open(args[1])
		if err != nil {
			return err
		}
		if args[0] == "continue" {
			execution.Continue(p)
			return nil
		}
		r, err := client(p)
		if err != nil {
			return err
		}
		if args[0] == "job" {
			return r.Job(args[2])
		}
		if args[0] == "ticket" {
			return r.Ticket(args[2])
		}
		return r.Watch()
	}
	if args[0] == "submit" && len(args) == 3 {
		return submit(args[1], args[2])
	}
	if args[0] == "merge" && len(args) == 2 {
		return merge(args[1])
	}
	if args[0] == "long" && len(args) == 2 {
		return long(args[1])
	}
	if args[0] == "first" && len(args) > 2 {
		return first(args[1], args[2:])
	}
	if args[0] == "production" {
		return production(args[1:])
	}
	if args[0] == "review" {
		return review(args[1:])
	}
	if args[0] == "assess" {
		return assess(args[1:])
	}
	if args[0] == "plan" {
		return plan(args[1:])
	}
	if args[0] == "summary" && args[len(args)-1] != "--help" {
		return summary(args[1:])
	}
	if args[0] == "design" {
		return design(args[1:])
	}
	if args[0] == "architecture" {
		return architecture(args[1:])
	}
	if args[0] == "prepared" {
		return prepared(args[1:])
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), usage) }
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	// Private handoff from the selected Freehand request builder. Derive
	// identity from the same session as establish, never an argument.
	if (args[0] == "manager-context" || args[0] == "manager-save" || args[0] == "manager-notice") && flags.NArg() == 0 {
		current, err := sessions.Current()
		if err != nil {
			return err
		}
		if args[0] == "manager-save" {
			return managerSave(current)
		}
		if args[0] == "manager-notice" {
			return managerNotice(current)
		}
		pair, err := project.ForRequest(current)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(pair)
	}
	if args[0] == "start" && flags.NArg() == 0 {
		return sessions.Open(nil, execution.Settings{}.Manager())
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" || flags.Arg(0) == "-" {
		return errors.New(usage)
	}
	workspace := flags.Arg(0)
	if args[0] == "status" {
		return status(workspace)
	}
	var p project.Project
	var err error
	switch args[0] {
	case "establish":
		current, e := sessions.Current()
		if e != nil {
			return e
		}
		p, err = project.Establish(current, "", workspace)
	case "open", "resume", "stop":
		p, err = project.Open(workspace)
		if err == nil && args[0] == "resume" {
			execution.Continue(p) // A Mac without the helper has nothing else that does it after a crash.
			set, err := execution.ReadSettings(p)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if dir, err := p.ExistingOperations(); err == nil {
				if err = work.CheckRole(dir, "manager", set.Manager().Model); err != nil {
					return err
				}
			}
			return sessions.Open(&p, set.Manager())
		}
		if err == nil && args[0] == "stop" {
			return sessions.Stop(p.Manager)
		}
	default:
		return errors.New(usage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(p)
}

func first(workspace string, tickets []string) error {
	actor, err := sessions.Worker()
	if err != nil {
		return err
	}
	p, err := project.Open(workspace)
	if err != nil {
		return err
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	line, err := s.First(actor, tickets)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(line)
}

func managerSave(current project.Session) error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	var input struct {
		Base        project.Document
		Replacement *string
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if input.Replacement == nil || input.Base.Revision == "" {
		return errors.New("steering save requires a known base and replacement")
	}
	saved, err := project.SaveForManager(current, input.Base, *input.Replacement)
	var conflict *project.Conflict
	if errors.As(err, &conflict) {
		return json.NewEncoder(os.Stdout).Encode(conflict)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(saved)
}

// managerNotice gets the revisions the manager knows. Without an edit Text is
// empty and the manager is told nothing.
func managerNotice(current project.Session) error {
	var known map[string]string
	if err := json.NewDecoder(os.Stdin).Decode(&known); err != nil {
		return err
	}
	edits, err := project.Edited(current, known)
	if err != nil {
		return err
	}
	var notice struct {
		Text  string
		Edits []project.Edit
	}
	notice.Edits = edits
	if len(edits) > 0 {
		notice.Text = sessions.Attributed("GUI 2", 0, 0, execution.SteeringEdited(edits))
	}
	return json.NewEncoder(os.Stdout).Encode(notice)
}

func printRevision(p project.Project, ref string) error {
	text, err := p.Revision(ref)
	if err != nil {
		return err
	}
	_, err = fmt.Print(text)
	return err
}
