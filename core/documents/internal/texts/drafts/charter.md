# Project charter — draft, awaiting approval

## Scope
Purpose, intended outcome, boundaries and resource allowance: to agree.

## Proposed authority
The user decides objectives, scope and delegation, and authorizes production separately. Changes to agreed architecture, functional requirements, scope, objectives, agent instructions, prompts or harness behavior, and increases to the resource allowance need user approval.

The manager reviews designs and the plan, can commission experiments and pause or resume affected work. Within the allowance the manager can allocate resources, adjust operations, investigate and authorize corrections below the agreed quality floor. The coordinator handles routine operations, progress, capacity, investigations and corrections within those terms.

## Communication
The manager discusses intent, decisions, significant departures and worthwhile improvements with the user. The coordinator refers unresolved questions to the manager, not the user. The user hears of accepted parts, of versions that come into use and of worthwhile improvements even if nothing is wrong, but not of each merge. Conversations with agents are kept.

## Principles
Architecture, design, planning, code and review follow `docs/principles.md`. If that would lead to a worse result in a case, the agent says so and why. Nobody departs from it silently.

## What the user sees
Whatever a person looks at or uses is the user's to design: what it shows, in which order and in which words. If work needs something a person sees, it comes to the user as a question before it is designed.

## New rules
Every new rule goes to the user for approval, with its reader and its place, before anybody gets it.

## When a ticket may go in without a design
Only if it changes how something works inside, and not what a person or an agent sees or can rely on, how the parts work together or which part owns a rule, or what is stored. If one of these applies, or in doubt, the architect decides. Each such ticket gets a code review after its merge.

## At the end of each assignment
- The whole core is reviewed for what can go or become simpler. Only what costs something becomes work, and the user hears the result.
- The manager looks at what each kind of review has found, and proposes to drop what finds nothing that matters.
