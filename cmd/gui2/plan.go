package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// modelHelp is what plan detail and review fix both say about Model.
const modelHelp = `Model (one that
           Models in the project's settings.json lists as {"Model": NAME}, or with "Sandbox": true, or "Maker": LOGIN for a model of another
           maker; with "Efforts": [...] Effort is one of these, and the first if it is empty; a second implementer gets the usual one. While Models lists one that
           runs in the sandbox, every implementer sees only the code as it is now and the order, without the history. Put into
           the order what it needs from anywhere else.)`

const planUsage = `gui2 plan ACTION WORKSPACE [REVISION]
  Where an object goes on stdin, write it as plain text (gui2 --help says how) or as JSON.
  record   from the attached planner of this design, one JSON object on stdin:
           Job, Output, Release (as assigned), Previous (prior plan revision or empty),
           Suggested narrative: Sequence, Parallel, Verification, Alignment (design and architecture checks),
           Tickets (array of Ticket, Stage, Title, Description, Size, optional Also: other covered stages,
           and optional Requires: implementation ticket IDs).
           ExpectedLines (optional number in a ticket, or in detail without a design): lines added plus removed, without tests.
           Kind (optional, in the same places): part (something new, or something that can do more), repair, removal, tests or documents.
           Sensitive (optional, in the same places): true or false, whether a fault in it would do much harm. Left out: not known.
           Shared (optional array of Stage, Ticket, Plan: link a local stage to a ticket in another current plan).
           A plan is not an executable order or approval. It has at least one ticket and can leave out whole
           stages. Nobody is reminded of a stage left out, and an order that needs it waits until a later plan
           has it. Plan a stage completely: once all its planned tickets are on main, it counts as ready to be
           judged. A started ticket keeps its order if a later plan words it differently or leaves it out, and
           counts for its stage. Its name cannot be used for another stage. An accepted stage gets no new ticket.
  detail   from the attached planner of the ticket: of the plan that has it, not of one that borrows it. Without a
           design (below) from planner or the attached architect:
           Ticket, Goal, Boundaries, Sources, Verification.
           With Previous (the order revision that this one replaces) give only what changes: A FIELD LEFT OUT STAYS
           as in that version, and one that is given empty becomes empty. The same holds for JSON, also for Model,
           Files, Effort and Sensitive, which JSON used to clear when they were left out.
           Leave Plans out: the plans in force that have the ticket or borrow it are taken, also anew with Previous.
           If given, they are all of these revisions. Optional: Effort
           (low, medium, high, xhigh or max, if not the implementer's usual), ` + modelHelp + `, Files (array of paths
           from the root of the repository: the implementer has these files in full from its first call, as they are when it starts) and RequiresStages
           (Stage, Revision pairs for external functional prerequisites only; Revision is the design output).
           RequiresTickets (optional, with and without a design: array of ticket names): the order starts by itself once all
           of them are on main, also those that its plan names. Each has an order, has started or is merged; any other
           name, and a withdrawn ticket, is refused.
           Only if the manager asked for a ticket without a design, from planner (not the planner of one design) or the architect:
           Title, Reason (why it is done) and Acceptance (what must hold afterwards) instead of Plans and RequiresStages. Its Ticket is a new
           name. It cannot wait for a stage, only for tickets, and no plan can require it. It is done when it is merged, and
           then gets a code review. The architect can record one only after its first architecture, and
           cannot replace an order that has Plans.
           If it corrects something, FromTicket: the started ticket that the fault came from, if you can say.
  exhausted  from an attached planner, for its own tickets: Reason (no more orders can be prepared yet), optional Tickets (names
           of those you wait for, also of other planners and of tickets still to come). You are asked again when one of them is
           merged or withdrawn, when your plan or an order of yours with Plans changes, when a held or returned design with
           tickets to order is released, or when another planner records the first plan of a design with a stage that one of
           your tickets needs. Without names, all but the first of these count.
           Refused if one of them is already merged or withdrawn: look again at what can be ordered now.
  reassign | withdraw  from the bound manager or the coordinator, about a started ticket, one JSON object on stdin:
           Ticket, Reason. Both free its place at once, and its agent can no longer check or submit. It is told
           once, with your reason. Its worktree stays as it is, also with work that was not committed.
           reassign: another implementer gets the same order as soon as there is a place, in a worktree of its
           own, with your reason and the place of the earlier worktree. Nothing more has to be done.
           withdraw: the ticket will not land or start again. The plan has to do without it: what is still
           needed is planned under a new name. A reassigned ticket can be withdrawn while its order waits.
           If the order itself is wrong, withdraw the ticket and have it planned anew.
           Refused while its change is being merged, and when the ticket is merged or withdrawn.
           After a refused merge both are possible again.
  takeback  from the bound manager, the coordinator or the attached planner of the ticket, and from the attached architect
           if the order has no Plans, about an order that has not started, one JSON object on stdin:
           Ticket, Reason. This version of the order does not start and is no longer in line. The name stays free: to put the ticket in line again, whoever may order it records a new version with
           detail, whose Previous is the order taken back. Nobody is told or asked for one, so write to
           whoever orders it if it should. Refused once the ticket has started, and for the correction of a finding.
  orders   latest detail receipts, not proof of current eligibility
  show     list assignments, each with the job of its Planner (a name for gui2 message send), current plan receipts
           and any release impact
  read     retrieve the retained plan at a revision`

func plan(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(planUsage)
		return nil
	}
	if len(args) != 2 && !(len(args) == 3 && args[0] == "read") {
		return errors.New(planUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	if len(args) == 3 {
		return printRevision(p, args[2])
	}
	enc := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "show", "orders":
		inv, err := work.Inspect(p)
		if err != nil {
			return err
		}
		if args[0] == "orders" {
			return enc.Encode(inv.Details)
		}
		return enc.Encode(inv.PlannerAssignments)
	case "withdraw", "reassign", "takeback":
		actor, err := sessions.Worker()
		if err != nil {
			actor, err = sessions.Current()
		}
		if err != nil {
			return err
		}
		var e work.Ended
		if err = input(&e); err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if args[0] == "takeback" {
			err = s.TakeBack(actor, e)
		} else {
			err = s.End(actor, e, args[0] == "reassign")
		}
		if err != nil {
			return err
		}
		execution.Continue(p)
		return nil
	case "record", "detail", "exhausted":
		actor, err := sessions.Worker()
		if err != nil {
			return err
		}
		s, err := work.Open(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if args[0] == "exhausted" {
			var report struct {
				Reason  string
				Tickets []string
			}
			if err = input(&report); err != nil {
				return err
			}
			return s.Exhausted(actor, report.Reason, report.Tickets...)
		}
		if args[0] == "detail" {
			var d work.TicketDetail
			text, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			if err = read(text, &d); err != nil {
				return err
			}
			if d.Previous != "" {
				given := d
				if d, err = s.Ordered(d.Previous); err != nil {
					return err
				}
				if given.RequiresStages != nil {
					d.RequiresStages = nil // JSON would fill in what an entry leaves out from the old one.
				}
				if err = read(text, &d); err != nil {
					return err
				}
			}
			receipt, err := s.Detail(actor, d)
			if err != nil {
				return err
			}
			execution.Continue(p)
			return enc.Encode(receipt)
		}
		var draft work.ImplementationPlan
		if err = input(&draft); err != nil {
			return err
		}
		receipt, err := s.RecordPlan(actor, draft)
		if err != nil {
			return err
		}
		execution.Continue(p)
		return enc.Encode(receipt)
	default:
		return errors.New(planUsage)
	}
}
