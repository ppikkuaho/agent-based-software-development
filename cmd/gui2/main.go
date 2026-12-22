package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gui2:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	const usage = `usage: gui2 start                      explore in a new Freehand terminal
       gui2 resume [--] WORKSPACE      return to the project's manager
       gui2 establish [--] WORKSPACE   bind this Freehand conversation and prepare drafts
       gui2 open [--] WORKSPACE        show the association and record paths without starting a session
       gui2 prepared --help             private assisted handover operations
       gui2 production --help           bound manager assignment and authorized entry
       gui2 pickup --help               run released design, planning, ticket or review work
       gui2 architecture --help         private architecture offer, review and retrieval
       gui2 design --help               private functional design handoff
       gui2 plan --help                 private implementation planning
       gui2 contact --help              send or answer project agent messages without starting work
       gui2 inbox WORKSPACE             implementation questions addressed to this session
       gui2 reply WORKSPACE             answer with Ticket, Number, Key, Answer on stdin
       gui2 investigate --help          record an integration failure cause
       gui2 coordinate --help           private coordinator correction and ticket completion
       gui2 assess --help               private coordinator assessment
       gui2 review --help               private independent review jobs and reports`
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "contact" {
		return contact(args[1:])
	}
	if args[0] == "pickup" {
		return pickup(args[1:])
	}
	if args[0] == "production" {
		return production(args[1:])
	}
	if args[0] == "review" {
		return review(args[1:])
	}
	if args[0] == "investigate" {
		return investigate(args[1:])
	}
	if args[0] == "assess" {
		return assess(args[1:])
	}
	if args[0] == "plan" {
		return plan(args[1:])
	}
	if args[0] == "design" {
		return design(args[1:])
	}
	if args[0] == "architecture" {
		return architecture(args[1:])
	}
	if args[0] == "inbox" || args[0] == "reply" {
		if len(args) == 2 && args[1] == "--help" {
			fmt.Println(usage)
			return nil
		}
		if len(args) != 2 {
			return errors.New(usage)
		}
		return delivery("contact", args)
	}
	if args[0] == "prepared" || args[0] == "coordinate" {
		return delivery(args[0], args[1:])
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), usage) }
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	// Private handoff from the selected Freehand request builder. Derive
	// identity from the same locked session as establish, never an argument.
	if (args[0] == "manager-context" || args[0] == "manager-save") && flags.NArg() == 0 {
		current, err := sessions.Current()
		if err != nil {
			return err
		}
		if args[0] == "manager-save" {
			return managerSave(current)
		}
		pair, err := project.ForRequest(current)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(pair)
	}
	if args[0] == "start" && flags.NArg() == 0 {
		return sessions.Open(nil, execution.Manager())
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" || flags.Arg(0) == "-" {
		return errors.New(usage)
	}
	workspace := flags.Arg(0)
	var p project.Project
	var err error
	switch args[0] {
	case "establish":
		current, e := sessions.Current()
		if e != nil {
			return e
		}
		p, err = project.Establish(current, "", workspace)
	case "open", "resume":
		p, err = project.Open(workspace)
		if err == nil && args[0] == "resume" {
			return sessions.Open(&p, execution.Manager())
		}
	default:
		return errors.New(usage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(p)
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

func printRevision(p project.Project, ref string) error {
	text, err := p.Revision(ref)
	if err != nil {
		return err
	}
	_, err = fmt.Print(text)
	return err
}
