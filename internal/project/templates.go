package project

// These are proposals for discussion, not approved instructions or decisions.
const charter = `# Project charter — draft, awaiting approval

## Scope
Purpose, intended outcome, boundaries and resource allowance: to agree.

## Proposed authority
The user decides objectives, scope and delegation, and authorizes production separately. Changes to agreed architecture, functional requirements, scope, objectives, agent instructions, prompts or harness behavior, and increases to the resource allowance need user approval.

The manager reviews designs and the plan, can commission experiments and pause or resume affected work. Within the allowance the manager can allocate resources, adjust operations, investigate and authorize corrections below the agreed quality floor. The coordinator handles routine operations, progress, capacity, investigations and corrections within those terms.

## Communication
The manager discusses intent, decisions, significant departures and worthwhile improvements with the user. The coordinator refers unresolved questions to the manager, not the user. The user hears of accepted parts, of versions that come into use and of worthwhile improvements even if nothing is wrong, but not of each merge. Conversations with agents are kept.

## Principles
Architecture, design, planning, code and review follow ` + "`docs/principles.md`" + `. If that would lead to a worse result in a case, the agent says so and why. Nobody departs from it silently.

## What the user sees
Whatever a person looks at or uses is the user's to design: what it shows, in which order and in which words. If work needs something a person sees, it comes to the user as a question before it is designed.

## New rules
Every new rule goes to the user for approval, with its reader and its place, before anybody gets it.

## When a ticket may go in without a design
Only if it changes how something works inside, and not what a person or an agent sees or can rely on, how the parts work together or which part owns a rule, or what is stored. If one of these applies, or in doubt, the architect decides. Each such ticket gets a code review after its merge.

## At the end of each assignment
- The whole core is reviewed for what can go or become simpler. Only what costs something becomes work, and the user hears the result.
- The manager looks at what each kind of review has found, and proposes to drop what finds nothing that matters.
`

const currentWork = `# Current work — draft, awaiting approval

## Agreed priorities and progress

No work agreed yet.
`

const design = `# Design in discussion

## Vision
Problem, users, purpose, outcomes and measures of success.

## Concepts
Capabilities and how they relate.

## Behavior
Actions, observable results, responsibilities, rules and exceptions.

## Technical constraints
Platforms, existing systems, technology and resource limits.
`

const decisions = `# Decisions

## Proposals and open ideas (not authority)

## Agreed decisions

For each: date and user's words with source, proposal answered and revision, scope, reason and decision replaced (if any). Record this project's charter approval and current work approval separately.
`

const practice = `# Project practice

Initiation: confirm identity, workspace, original manager session, shared drafts and records. Adapt both drafts together; neither a template nor another project's approval is authority here.

Design: trace the user's words to the intended outcome. Walk through an example and its opposite. Ask what could change independently, who decides and what would demonstrate success. Compare the simplest alternatives. Record the design as it emerges, not as a questionnaire.

Example: “Could we export?” is an idea. A later agreement on one format should name the proposal, its scope and why it was chosen; it does not approve other formats.

Readiness: compare the design and decisions to the original conversation, check independent evidence for missing or changed meaning, settle discrepancies and refer substantive questions. Prepare the architecture assignment. Readiness is not authorization to start production.

Keep plans and personal lists separate. Communicate completion under this charter before archiving an item. Keep useful or doubtful items visible; retain removed work in the archive.

Principles: setup writes ` + "`docs/principles.md`" + ` if the project has none. Bring it to main with the project's first change; agents read it in worktrees of their own and would not notice that it is missing. What the user wants different for this project is changed there.

While you talk: keep the design documents current, so that they always say what was agreed last.

Before the work is divided: show the user one example of a slice, and ask whether it feels right for this project.
`
