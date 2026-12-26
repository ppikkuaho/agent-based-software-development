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
Of every change, however small, the architect is asked: What would the part look like if it had always done this, and in which part does it belong? The answer stands in the order. Only what the user themselves calls small and in no need of a design goes in without this question, after they have seen the change and said OK.
- What other parts rely on stays as it is: it may go in without a design.
- Something that other parts rely on changes: the architect changes the drawing first and tells the manager.
- It has no home in the parts there are, or tasks move between them: that area is designed anew. The user sees what it has to do before anybody draws it, and decides on the result.

What is the user's goes to the user. Each ticket without a design gets a code review after its merge; only for what the user themselves called small does their own look take its place.

## At the end of each assignment
- The whole core is reviewed for what can go or become simpler. Only what costs something becomes work, and the user hears the result.
- The manager looks at what each kind of review has found, and proposes to drop what finds nothing that matters.
