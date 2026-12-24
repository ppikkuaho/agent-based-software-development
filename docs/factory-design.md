# Factory production

The factory turns agreed work into working software. Project intake precedes the recurring production process. [How we build here](principles.md) applies to every handoff: agents direct the system.

## Initial build

For the first working milestone, the user asks Claude Code to start GUI 2. Freehand opens in a terminal window. The user can establish a project through conversation, use the shared steering documents and resume the project later. This milestone does not require an autonomous factory. Keep the core usable by a future graphical interface. Defer interaction design, including the graphical steering panel, until the core works and the user can produce work efficiently through it.

Design the architecture of the entire project in one initial job. Build session execution and persistence, shared steering, project management and basic job execution with the existing development environment. The factory builds GUI 2 itself.

## Shared steering

The user and manager work on the same two short Markdown files. The charter describes scope, authority and communication. The checklist shows agreed work and completion. `gui2 status` shows operational progress. Keep roadmaps, plans and individual execution lists separate. Use the documents before building the graphical panel. The panel will edit the same files without a synchronized copy or separate database.

Give the manager both documents in full at startup, on resume, on waking with fresh context and after compaction. Support ordinary Markdown editors and guard against the manager overwriting an unseen edit.

Before the manager’s next model call, Freehand tells it which file somebody else changed. Suggested response: read the latest file before acting on it. Do not inject the full text during active work, replay intermediate saves, wait for a user message, rewrite earlier context or repeat the manager’s own edits. Use no periodic reminder, automatic continuation or separate monitor. Keep this independent of review and cache timing.

The manager can archive completed tasks after communicating their completion and once they no longer help the current discussion. Keep archived work available. When in doubt, keep the item visible. Keep upkeep instructions outside the charter.

## Project intake

When the user decides in conversation to start a project, the agent handles setup. The current session becomes the project manager and retains the conversation. The user does not need to select anything in the GUI.

The agent uses a short checklist and templates for most items:

- Establish the project identity and workspace.
- Associate the current session with the project.
- Prepare the shared charter and current work document.
- Set up the project records.

Base the steering templates on experience with GUI 2, including which decisions the user wants to influence. The manager adapts both documents and obtains the user’s approval for each project. Approval on an earlier project does not transfer.

The manager maintains the design documents as the free-form conversation progresses. The shared practice includes the initiation checklist above, a design method, document templates, thinking tools, reference examples and a production readiness checklist. Build on requirements traceability, simplicity principles and established design methods. The user and manager can adapt the practice. Keep what proves useful and drop unnecessary work.

Use eight logical categories. Combine related material where convenient. Technical architecture remains the architect’s responsibility.

| Category | Contents |
|---|---|
| Project vision | Problem, purpose, intended users, outcomes and success criteria |
| Conceptual design | Main concepts, capabilities and relationships |
| Logical design | Behavior, workflows, responsibilities, rules and interactions |
| Development philosophy | Engineering principles, quality expectations and trade-offs |
| Technical constraints | Existing systems, platforms, technology choices and resource limits |
| Decision log | Agreed decisions, sources, reasons and superseded decisions |
| Project charter | Scope, authority and communication |
| Current work | Agreed work, progress and current priorities |

Setup does not start the production coordinator or other factory roles. Before the architecture handoff, the project manager checks the consolidated design against the original discussion and agreed decisions. Independent handoff verification then selects passages that could show omissions, additions or changes of meaning. The manager compares the passages, resolves discrepancies, refers substantive open questions to the user and prepares the first architecture assignment.

The user authorizes production in conversation. The project manager then submits the first architecture assignment. The system starts the production coordinator and the architect. Agreement on the assignment’s scope alone does not start production.

The architect needs enough information to design the structure of the whole project in one initial job. Modules and interfaces can be refined later. Detailed functional design and implementation planning proceed in waves.

## Project manager

Start with one interactive project manager per project. The manager works with the user on design, answers questions, checks decisions with the user and makes sure the project delivers the intended outcome. The manager can consult any project agent directly. Reconsider sharing the manager across projects based on experience.

Closing the terminal disconnects the user, not the manager. The same manager continues in the background, receives messages and acts within its delegated authority. Reconnecting shows the same conversation, including activity while the user was away. Only an explicit owner kill stops the manager by intent. Pausing production is a separate operation and still suspends autonomous activity.

The production coordinator runs daily factory operations and resolves routine problems independently within its authority. It has no direct contact with the user. Its persistent session and context are separate from the project manager’s so production can continue during design discussions.

Both agents consult the same project records and operational information. The project manager answers directly when these sources suffice, asks for clarification as needed and communicates user decisions for action. The coordinator can consult the agreed requirements, design, decision rationale, original discussion or project manager. Avoid routinely forwarding whole conversations, which can include ideas the user has not approved.

Both roles use one charter and one current work document. The manager maintains objectives, scope, priorities and decisions with the user. The coordinator reports relevant changes.

Use written defaults that each project can override in its charter:

- The manager reviews the architecture, functional design and overall implementation plan. It can commission experiments, pause affected work and resume it when the problem is resolved. It assesses significant departures from the agreed design.
- The coordinator sets the order in which ready work starts, maintains capacity, allocates resources within the project allowance, adjusts operational settings, answers routine questions and has a main that does not pass repaired. It can commission routine corrections within the agreed design.
- The coordinator can ask the manager for advice. It refers unresolved problems, questions of user intent, possible design changes and decisions outside its authority to the manager. It passes along worthwhile improvements it encounters during ordinary work.
- A separate factory function will identify improvement opportunities later. The manager evaluates proposals and presents and discusses worthwhile improvements above the quality floor with the user.
- Obtain user approval before changing agent instructions, prompts, harness behavior, agreed architecture, functional requirements, project scope or objectives, or increasing the project’s resource allowance.

The coordinator handles routine events and scheduled reviews of production health and efficiency. The manager handles selected events and need not review project direction frequently. Suspend autonomous activity when a project pauses or stops. Review intervals and resumption rules remain open.

Keep objectives, requirements, authority, priorities, significant decisions and current management concerns in context. Let the manager query progress, active work, dependencies, resource use, metrics and open issues. For investigation, provide access to code, agent conversations, detailed designs, execution logs and historical evidence.

Configure cache refreshes separately for each role and independently of reviews. The default refresh interval is 55 minutes. Which roles start with refreshes enabled remains open. Combine calls when both are due and avoid an extra refresh if normal activity refreshed the cache. Later, replace fixed timing with a cache tracker that accounts for the model and harness.

The coordinator judges whether to investigate a production stall or suspend routine reviews during inactivity. The manager assesses project-level inactivity. Keep the sessions when the caches expire.

## Software and agent responsibilities

Apply [How we build here](principles.md) to each operation. The owner accepted this division on December 22. The software preserves the work and enforces the constraints necessary to carry it out. Agents decide how to use those capabilities.

| Software responsibility | Agent responsibility |
|---|---|
| Store a ticket | Decide what the ticket should contain |
| Expose dependencies | Decide which dependencies are necessary |
| Detect circular dependencies | Decide how to resolve them |
| Provide a verification command | Decide what needs verification |
| Record a failed check | Investigate why it failed |
| Preserve an assignment | Decide how to proceed when blocked |
| Provide communication tools | Decide whom to consult |
| Record a review finding | Decide whether something is a defect |
| Record a correction and its evidence | Decide whether the result meets the agreed standard |
| Provide operational information | Decide whether to intervene |
| Enforce delegated authority | Exercise judgment within that authority |

## What each role delivers

A **stage** delivers a capability with acceptance criteria. A **ticket** gives an implementer a checkable part of that work. A stage can span several modules. Each role makes decisions within the agreed scope and design. Its method is guidance. Its responsibilities and handoffs are agreed.

| Role | Decisions within scope | Handoff |
|---|---|---|
| Architect | Use the user’s design, quality goals and likely changes to define components and deep modules. Design interfaces separately. | Give the designer assignments identifying the requirements, modules and interfaces involved. |
| Designer | Turn assignments into stages. Define what each capability does and how to tell when it works. | Give the planner the stages, functional designs and acceptance criteria. |
| Planner | Plan the sequence, dependencies, parallel work and verification across tickets. | Prepare short work orders close to execution and identify which can proceed independently. |
| Implementer | Choose how to build the assigned behavior within the agreed interfaces. | Deliver the working change and verification results. |
| Test engineer | Own how the project is compiled and tested, its long tests and the time budget. It starts with the first result of a long test and then works only when a message comes. | Hand in its own changes with `gui2 submit`. Ask the planner for a ticket for larger work. |

## How jobs start

Think of handing work to a capable colleague. **The assignment itself is the prompt**. Supply the relevant context and tools with it. Do not require a separate role prompt that repeats the work. Architect, functional designer, planner, test engineer, code review and implementer are also told at the start to read [the principles](principles.md); the words are in `internal/execution/roles.go`.

For example, the system launches the architect with the authorized assignment. The architect does the design work, compares the two interface proposals and ends the turn by handing the architecture and functional design assignments back to the system. The system records the handoff for manager review. When the manager releases an assignment, the runner can start the designer. It does not choose the better interface or direct the architect’s reasoning.

Favor a shared runner. Check eligibility when relevant state changes, a worker exits or the factory starts or restarts. Keep runners independently changeable.

The runner looks for pending jobs. Check that any dependencies are complete and that the role has capacity if a limit applies. For many jobs, pending status alone may suffice. The runner claims the job so another runner cannot start it, loads the predefined role and instructions, starts the agent with its inputs and records the outcome.

A process-held lock indicates local ownership. Execution status shows whether the worker is working or waiting. Either way, it keeps the claim. Check assigned work periodically and wake an agent to investigate apparent inactivity. The user suggested about once a minute as the check interval. Inactivity alone does not call for stopping the worker.

Recover without losing work or starting the job twice. A local lock prevents concurrent owners. It cannot tell whether a submission succeeded just before a crash. That case needs investigation before a retry.

Within a role, prefer one runner and one model that retains context. Give the agent the objective, high-level guidance and established practices. Let the agent coordinate internal steps without a separate trigger for each step. Avoid additional agents when the agent can do the work itself.

Keep each role’s behavior separate from dispatch. A change to the planner’s sizing guidance should require one instruction edit. Changing the model for one role should take one setting change without edits to prompts, other roles, ticket formats or dispatch. The user retains approval over agent instructions.

## Delegated sessions

Use a small delegation command to start Freehand sessions and collect results or failures. The initial headless checks used scripted replies, not the full delegation process. Give each session a narrow assignment and instructions for starting, working and signing out. Keep the sign-out check simple. For an implementer, compare the receipt with the recorded submission, not Markdown formatting. A missing sign-out does not erase a submission. Investigate before retrying. An agent that stops early gets one reminder; if it stops again, the coordinator is told.

Use one message link from any session to any other session. The sender addresses a session and supplies a message. The recipient gets it as if the user opened that same session and typed it. An idle session wakes; a busy one receives the message at the same safe input boundary as typed text. The system’s template identifies the message as coming from an agent, not the user. Delivery does not depend on the recipient’s role, the subject or the existence of another job. The existing session identity, pause and delivery rules still apply.

Any agent on a project can message any other. The software does not restrict it; guidance says how to use messages, whom to contact usually and to use them only when necessary. A worker asking the original planner a question and a manager consulting the original architect use the same mechanism. Neither message creates a job or grants user authority. Conversations are kept, so an agent can still be asked later.

## Architecture handoff

In the manual simulation, a factory builds GUI 2, including its interface and factory. Assume production is authorized only for this exercise. Start with one pending architecture job and no downstream jobs. Intake is separate. The examples below describe information exchanged, not required files or an approved product breakdown.

When comparing module structures, ask: If several actors implemented different features at the same time, where would they repeatedly need to change the same code or documents?

Use the module map and requirements traceability to connect each feature to the modules, settings, agent instructions and checks that implement or use it. Point to the authoritative source of a changing value. Where the same fact appears elsewhere, make those locations easy to find. Start without a separate registry.

Establish the project structure early. Refine modules and interfaces as needed. Recommended sequence: establish quality goals and likely changes, map domains, compare component structures, select one and define its modules. Write the interface assignments. Compare the returned proposals, consolidate the architecture and issue functional design assignments. Keep the assignment template below at its current size. Establish architecture checks and test the architecture against a working implementation when available.

Make the architecture available to the designer. The project manager checks alignment before releasing affected assignments. Each released assignment gets a designer of its own, a fresh agent with focused context, so several can work at once. Interface comparisons stay separate, and planning and implementation on completed designs can proceed concurrently.

| Input or output | Template contents |
|---|---|
| Project inputs | Vision, conceptual and logical designs, development philosophy, technical constraints, steering documents and decisions |
| Architect inputs | Project inputs, architectural design method and any existing architecture |
| Module map entry | Name, purpose, responsibilities, decisions the module owns and hides, dependencies, consumers, likely changes, interface reference |
| Interface proposal | Purpose, callers and use cases, operations, inputs and outputs, guarantees, failure behavior, example use, trade-offs |
| Architecture | Brief, domain and component maps, modules, selected interfaces, decisions and design assignments |
| Design assignment | Identity, functional area, purpose, relevant user requirements, modules, interfaces, architectural constraints, known dependencies, expected deliverables |
| Designer inputs | Assignment, relevant user-level design, architecture and module map, applicable interfaces, development philosophy and design principles |

## Interface design

The architect delegates two independent interface proposals to two subagents or their equivalent within one architecture job. Both receive the same architecture, module responsibilities and relevant documentation. The same architect evaluates both proposals on the same scenarios, records the choice and continues with the architecture. Use the delegation command. Claude Code and Codex are possible reference patterns. The prompt template remains open.

1. **Caller-first design:** Identify who uses the module and what they need to do. Compare how each alternative handles those tasks.
2. **Scenario-based evaluation:** Try a likely change against both designs. Compare what callers must know and which other modules would need edits.

## Architecture checks

Recommended approach: use language visibility rules and automated checks for permitted dependencies, published interfaces and dependency cycles. Review whether the modules follow [How we build here](principles.md). At the end of each assignment the whole core is reviewed for what can go or become simpler.

## Functional design

Turn the agreed design and architecture into the simplest set of coherent, independently deliverable capabilities that meet the requirements. Use these steps as guidance:

1. **Understand** the assignment, user’s goals and architectural boundaries. If the user-level design leaves a product decision unresolved, refer it to the user.
2. **Trace** how a user or another component would use the capability.
3. **Slice** the work into stages and identify dependencies between them. Try user story mapping: group related user activities and identify what each stage makes possible.
4. **Specify** upcoming stages in rolling waves. Outline the whole functional area early. Later passes can be separate design assignments. Define behavior and acceptance criteria, adding representative scenarios where they clarify behavior.
5. **Check** the result against the user’s requirements, architecture and simplicity principles before handing it to the planner.

## How to divide work

For each project, show the user an example slice and confirm the approach. Prefer **vertical slicing**. When the end use is uncertain, it can make more sense to develop and refine a building block first.

Favor work across stages when it lets implementers proceed independently. Different stages can share a dependency, and tickets in the same stage can be independent. To reduce merge conflicts and rework, favor independently changeable modules with clear interfaces and little shared state. Use current dependency information and consider which parts of the code each ticket will change.

Small batches: make a ticket as small as it can be and still deliver something that can be shown and merged by itself. Small tickets let more agents work at once, hold others up for less time, and can go to smaller, cheaper models. Do not split what can only be understood together. A small project gets a small process.

The coordinator handles operational settings. Changing the planner’s instructions requires user approval.

Scale the design detail and work breakdown to the size of the project and the change. Keep acceptance criteria at the level of the work they assess. A stage can fit in one ticket.

If the functional acceptance criteria suffice for the ticket, use them directly.

## Implementation planning

The implementation plan is a collection of planned tickets. Each ticket becomes its own executable work order when the planner adds the details needed to start. Its identity stays the same. An executable ticket can still have unmet dependencies.

Suggested inputs for the walkthrough:

| Handoff | Inputs |
|---|---|
| Designer to planner | Stage, functional design and architecture references, acceptance criteria, functional dependencies, scope and constraints |
| Ticket preparation | Planned ticket, stage design, architecture and interfaces, current code, completed and ongoing work, planner instructions |
| Planner to implementer | Executable ticket, relevant functional design, architecture and interfaces, development principles, codebase, development environment and implementer instructions |

The functional designer checks the design against the requirements and architecture and submits a planning job with the design and its requirements traceability matrix. The manager uses the same alignment review as for architecture before releasing affected planning work. The runner handles execution.

Start with one persistent implementation planner per project. Establish whether planning throughput limits progress before adding planners for capacity. Predetermined system rules decide when to request work. The planner prepares the work on request, without a deadline from the trigger.

Suggested planning method: understand the design and existing code, divide the work into coherent units, organize dependencies and parallel work, specify upcoming orders, then check coverage, scope and feasibility.

| Level of detail | Ticket contents |
|---|---|
| Planned | Identity, title, brief description, dependencies and rough size |
| Executable | All planned fields plus the detailed assignment, current implementation context, specific scope and boundaries, and verification expectations |

Keep the work breakdown, dependencies and execution order reasonably stable. A vertical stage can include work grouped by technical responsibility. The planner can report when no more independent work is available.

When first dividing the work, look for parallel work across functional areas. Distinguish dependencies the work requires from those introduced by the proposed sequence. Consider doing work that unlocks several independent tickets early. Check for likely overlap in code, tests and documentation. Keep related changes together when splitting them would cause unnecessary coordination or rework.

Work in rolling waves. Add executable details as close as practical to the start of implementation. Check completed work, including unmerged changes, work in progress and available interfaces. Revisit the plan’s assumptions and the difficulty of the remaining work. Aim to avoid rework and shorten the time to landing, accounting for ticket content and how the work is divided.

Start with a simple replenishment rule based on implementation capacity and tickets that implementers can take together. The planner is asked for more when fewer than four orders are ready; `OrdersAhead` in the project’s `settings.json` changes the number. Aim to cover expected demand during preparation. Draw on independent work across stages and prepare orders close to use to reduce rework if assumptions change. The user favors telling the planner roughly how many additional tickets are needed and why, with discretion to keep related work together.

The designer identifies dependencies between capabilities. The planner determines implementation dependencies and checks that the work covers the stage without expanding its scope. The planner and implementer share detailed test design.

Proposed verification handoff: the planner identifies where and when to verify each part and the combined result. The implementer chooses technical checks for the current ticket. Independent QA can exercise the original acceptance scenario.

The planner checks the plan against the functional design and architecture. The manager reviews the overall plan when first established or materially revised. Routine tickets need no separate approval. The coordinator handles non-blocking ticket sampling. The user suggested adjusting the frequency based on the observed error rate.

Keep the work order short. State the objective and scope. Link to the relevant requirements, functional design, architecture, interfaces and acceptance criteria. Include only context from earlier work that helps the implementer. Which dependencies to show remains open.

## Implementation environment

Use a separate Git worktree per implementation ticket and manage storage as volume grows. The implementer can read the entire project. Its assignment and the agreed architecture determine what it can change. Start with minimal context. The planner considers overlap, but initially the implementer needs no separate briefing on other workers’ expected changes. Revisit this if rework warrants it.

Keep the development environment available throughout the assignment. Allocate compute for substantial builds and checks separately when needed. A worker can edit on one machine and run a check on another. Where possible, let the implementer request the operation and leave placement, caching, resource allocation, output collection and cleanup to the infrastructure. The first deployment need not distribute the sessions themselves. Account for limited disk space when sharing tools and caches, staging inputs and retaining outputs.

Allow lightweight shell operations and small checks in the worker’s environment. Favor the pool for larger tests and similar work to avoid overloading the Mac. Keep the infrastructure details the implementer needs to a minimum. Avoid intercepting and classifying every command.

Each project names the checks of a merge in `pipeline.json`. An implementer can run any command, such as a single test, with `dev run`.

The implementer waits for the result. It identifies the version checked. Later changes are not automatically covered.

Return a concise outcome with duration, counts where applicable, failures and short relevant error messages. Give references to the full results and log so the implementer can retrieve details when needed.

## Implementation

When a ticket is eligible and capacity is available, the runner claims it, selects the model and execution settings, creates the implementation environment and starts a fresh implementer with the ticket and role instructions. The runner monitors execution. An individual execution list, if used, stays separate from the shared steering documents.

Suggested method: understand the assignment, investigate the existing code, design the simplest solution, implement, verify, simplify and submit. Justify permanent tests before writing them. Disclose any independent refactoring so it can be checked.

Implementers organize files by responsibility within each module. Separate responsibilities that can be understood and changed independently. Keep the public interface independent of the file layout. Code review checks that each file groups related responsibilities. Suggested guidance: split files without creating extra modules or abstractions solely for the split. Treat file size, frequent changes and merge conflicts as signals. Avoid a fixed line limit.

When changing a rule, trace it from its owner to affected consumers and check the observable result. For example, after changing the replenishment policy, inspect the request and instructions the planner actually receives.

Use `dev submit` to identify the ticket and submitted code version, record the report and merge the change. The system collects available evidence automatically, including the code changes, for which the user suggested the Git diff. The implementer supplies the information requiring judgment.

Submission template: ticket reference, changes, verification results, permanent tests and their justification, refactoring performed, known limitations and unresolved issues. Temporary checks do not automatically become permanent tests.

The merge ends active work and releases the implementation slot. A change that is refused stays with its implementer, who corrects it and submits it again. Retain the session and work for questions.

The correction of a finding is a ticket of its own. It waits in the same line and takes a slot like any other.

| Question or decision | Who handles it |
|---|---|
| Implementation details and refactoring within scope | Implementer |
| Assignment question or changed assumption | Ask the planner directly. |
| Routine production problem | Production coordinator |
| What the user intended | Project manager, consulting the user as needed |
| Incomplete functional design or a proposed change to an interface | The designer or architect supplies the relevant expertise. Refer significant departures to the project manager. |
| Change to agreed architecture or user requirements | User approval required |

Notify the recipient on referral. A message alone neither starts a job nor changes ticket state. If an answer is needed to continue, the implementer asks and registers a wait, retaining the assignment until the reply resumes it. Put this in the instruction, not extra guards.

Suggested message: source ticket, subject, problem or question, relevant context and effect on current work.

## Alignment at every handoff

Compare each result directly with the high-level design written by or agreed with the user. Check for conflicts, missing or changed behavior, and additions beyond the agreed scope. Correct departures in the downstream work. Ask the user before expanding scope or changing the agreed design.

The architect submits a requirements traceability matrix with its self-check. For each requirement, identify the design response, assessment, rationale and evidence. A reference can suffice for a match. For departures, explain the constraint, alternatives, cost of preserving the requirement and recommendation. Link directly to the supporting file or other evidence wherever possible.

Use one continuous project manager session. The intended compaction limit is 1 million tokens. The effective limit depends on the selected model and harness and needs verification. The manager compares the architecture with the original requirements, then checks the matrix and supporting evidence. The manager can ask the architect for clarification. Review for departures, not for preferred alternatives.

| Finding | Manager action |
|---|---|
| Meets the requirements | Release the relevant assignments. |
| Unjustified departure | Return it to the architect for correction. |
| Evidence supports changing the design | Verify the reason and ask the user to approve the change. |
| Unclear requirement or insufficient evidence | Request clarification or investigation. |

Hold affected assignments until resolution. Other assignments can proceed if the architecture permits that separation. On revision, keep the same reviewer and check outstanding findings, effects of the changes and continued alignment. Reopen accepted decisions only for relevant changes or new evidence.

## Verification and feedback

Implementers verify their changes before submission. The merge checks the integrated result. Keep required checks fast and avoid repeating expensive checks that add no information. Longer tests run after the merge, on the newest main: `pipeline.json` says for each whether at every merge or after how much time. Independent QA follows the merge and does not block it. QA and code review have distinct responsibilities.

| Activity | Inputs and work | Result |
|---|---|---|
| Implementer verification | Give implementers the requirements and the means to check their understanding. Verify the change against the ticket. | Submit the change and verification results. |
| Merge | Combine the change with the current main branch and run required integration checks, one change after the other. | Land a passing change or report failures and conflicts to the implementer. The merge makes no product or architecture decisions. |
| Independent QA | Use exploratory testing to compare the delivered capability with the user’s requirements, functional design, acceptance criteria and examples. Look for missing, incorrect or extra behavior and unnecessary complexity in use. Use the ticket and implementation report to identify gaps in prior checks. | Report requirements examined, checks performed, observed discrepancies, unverified behavior and conclusion. |
| Code review | Review related changes frequently. Compare code and disclosed refactoring with the original requirements, design, architecture and interfaces. Check necessity, simplicity, module depth, coupling, file organization, readability, ease of change and whether tests are necessary and effective. | Report design departures, unnecessary functionality or complexity and defects or missing behavior found by reading code. Explain the effect and proposed improvement. Do not repeat functional QA. |

Suggested practice: run the checks of a merge in parallel, review recently merged changes together and use early QA to assess ticket sizing. For independent QA, derive expected behavior from the requirements before reading the implementer’s account.

Implementers and QA can use temporary checks. Before writing a permanent test, explain which requirement and behavior it protects, why failure matters and what existing tests miss. Assess findings before planning corrective work.

Record landing, complete the ticket when its acceptance conditions hold, update stage progress, release newly eligible work and free unnecessary workspace resources. The production coordinator checks the integrated capability against the stage’s functional acceptance criteria using the implementation and integration results. It requests additional verification where evidence is missing. It confirms stage completion when the criteria are met. The manager tracks overall progress. Changes to agreed design need user approval.

If a change does not pass, `dev submit` tells its implementer what failed. The implementer finds the cause.

Initially, each completed stage triggers functional QA of the delivered capability and code review of the related changes. Run both independently and in parallel. The manager can request an earlier or additional code review. The completion of a planned ticket triggers neither check. A ticket without a design gets a code review after its merge. Adjust coverage based on what the checks find.

QA considers the experience of whoever uses the capability, including another agent or software component. Distinguish speculative additions from behavior needed to meet a requirement, even if the requirement does not specify that supporting behavior.

Both reviewers provide evidence and consequences. The coordinator assesses routine findings and decides what to correct, investigate, defer or dismiss within its authority. Refer significant departures to the project manager. Weigh simplification against its cost and consider optional improvements separately from acceptance. Dependent work can proceed during both checks. The manager decides whether a confirmed issue warrants pausing affected work.

## Quality floor

Each role applies the relevant minimum conditions without numerical scoring:

| Area | Minimum condition |
|---|---|
| Functional correctness | The implementation meets the agreed functional requirements and acceptance criteria. |
| Scope | The implementation adds no unjustified functionality beyond the agreed scope. |
| Architecture | Changes respect agreed module boundaries, interfaces and dependencies. |
| Simplicity | Significant mechanisms serve an identifiable need. No demonstrated unnecessary complexity materially impairs understanding or modification. |
| Maintainability | Responsibilities are identifiable. Ordinary changes do not require unnecessary changes elsewhere. |
| Verification | Required checks pass and permanent tests protect meaningful behavior. |
| Performance | The implementation meets applicable performance and resource requirements. |

A corrective finding identifies the unmet condition, evidence and practical consequence. Below the floor, the coordinator handles routine corrections and the manager assesses significant departures. When the work meets the floor, the manager discusses worthwhile improvements with the user. Otherwise accept the result without sending a review notification. A reasonable alternative alone does not require corrective work.

## Corrections

After integration, link a new corrective ticket to the original ticket or stage. The coordinator can assign a straightforward fix directly to an implementer. A fresh implementer makes it and can ask the original one. Route larger changes through the planner or the appropriate design role. The implementer verifies the correction and submits it through normal integration.

Set the condition for closing a finding when accepting it. After the fix lands, the original reviewer checks the finding and directly affected behavior. Close it once that condition holds. Assess new observations separately. If the problem persists, return the updated evidence to the coordinator for routine matters or the manager for escalated ones. Where closure requires judgment, the manager decides against the agreed standard. The reviewer’s evidence informs that decision.

## First stage: setup and resume

The user closes a session, edits the checklist and resumes the project. The first manager request must contain both current documents in full.

- **Architect:** Identify where project files, session identity and request construction meet.
- **Designer:** Treat establishing and resuming a project as one stage.
- **Planner:** Do not split what can only be understood together.
- **Implementer:** Verify the session identity and the contents of the first request after resume.
- **Merge:** Check the combined changes before landing.
- **QA:** After merge, open a second session in the same folder and verify that resuming the project still restores the intended conversation and current files.
- **Code review:** Check whether startup and resume duplicate knowledge about the documents.

## Measurement and simulation

Start collecting detailed operational data early, assuming low cost. Reconsider difficult or costly collection. The user suggested iCloud if local storage becomes significant. Track key performance indicators and retain enough detail to investigate changes beyond the initial metrics. The simulation can follow later to vary parameters, compare throughput and test hypotheses.

Measure what each check finds, including checks before implementation. Drop checks that do not find significant issues.

## Handoff review

This trace summarizes the preceding rules. Questions in the last column are unresolved. The review does not select a technical mechanism.

| Handoff | What starts the work and who acts | Success, failure or remaining question |
|---|---|---|
| Discussion to production | The manager checks the design, reviews independent evidence and prepares the assignment. The user authorizes production in conversation. | The manager submits the first assignment. The system starts the coordinator and architect. Without authorization, the assignment stays unsubmitted. |
| Pending job to worker | The runner checks eligibility on state changes, worker exit and startup. It claims the job, starts or resumes the appropriate session and records the outcome. | Investigate apparent inactivity and uncertain submission before retry. Conversations are kept, so a worker can be recalled at any time. |
| Architecture to functional design | One architect compares the delegated proposals, checks coverage and issues assignments. The manager checks alignment before affected work proceeds. | Return drift to the architect. Refer justified departures to the user. Release unaffected work where independent. |
| Functional design to planning | The designer checks the design and submits the planning job. The manager reviews the design before dependent planning starts. | A submitted job may still be waiting for release. Apply the same alignment and correction rules. |
| Plan to executable work | The persistent planner checks coverage. The manager reviews the first plan and material revisions. The system requests preparation; the planner elaborates existing tickets. | No routine ticket approval. If no more independent work is available, the planner says so and is asked again when something has changed. The plan review holds up no starts. |
| Ticket to submission | The runner starts a fresh implementer when dependencies and capacity permit. The implementer verifies the change and submits it once. | Route assignment questions to the planner, routine issues to the coordinator and questions about user intent to the manager. A waiting agent retains the assignment and resumes on reply. |
| Submission to landing | `dev submit` joins the change with main, checks it and merges it, or reports conflicts and failures. | A refused change stays with its implementer, who corrects it. The slot is free at the merge. If main itself does not pass, changes wait and the coordinator is told. |
| Landing to capability | Record landing and release eligible work. The coordinator compares implementation and integration results with the stage’s functional acceptance criteria. | Request any missing evidence. Confirm stage completion when the integrated capability meets the criteria. Independent QA and code review follow. |
| Stage to feedback | Stage completion starts QA and code review in parallel. The coordinator handles routine issues, the manager significant departures. | Continue dependent work unless the manager pauses it. A post-merge fix gets a linked ticket. The original reviewer rechecks the agreed condition. |

Operational settings such as ticket sampling, review intervals and batch size are separate from these handoffs. See current work for deferred choices.
