# Factory production

The factory turns agreed work into working software. Project intake precedes the recurring production process (D17, D18). The north star applies to every handoff: agents direct the system (D198).

## Initial build

For the first working milestone, the user asks Claude Code to start GUI 2. Freehand opens in a terminal window. The user can establish a project through conversation, use the shared steering documents and resume the project later. This milestone does not require an autonomous factory. Keep the core usable by a future graphical interface. Defer interaction design, including the graphical steering panel, until the core works and the user can produce work efficiently through it (D3, D159, D160).

Design the architecture of the entire project in one initial job. Build session execution and persistence, shared steering, project management and basic job execution with the existing development environment. Test the factory on GUI 2’s own code. Keep testing separate from routine adoption until the whole process is in place (D41, D42, D55, D158, D192).

## Shared steering

The user and manager work on the same two short Markdown files. The charter describes scope, authority and communication. The checklist shows agreed work and completion. The coordinator maintains operational progress. Keep roadmaps, plans and individual execution lists separate. Use the documents before building the graphical panel. The panel will edit the same files without a synchronized copy or separate database (D1, D3, D55, D56, D148, D159).

Give the manager both documents in full at startup, on resume, on waking with fresh context and after compaction. Support ordinary Markdown editors and guard against the manager overwriting an unseen edit (D171).

Live editing is deferred (D173). When enabled, Freehand notifies the manager which file changed before its next model call. Suggested response: read the latest file before acting on it. Do not inject the full text during active work, replay intermediate saves, wait for a user message, rewrite earlier context or repeat the manager’s own edits. Use no periodic reminder, automatic continuation or separate monitor. Keep this independent of review and cache timing (D2, D137, D171, D179).

The manager can archive completed tasks after communicating their completion and once they no longer help the current discussion. Keep archived work available. When in doubt, keep the item visible. Keep upkeep instructions outside the charter (D4, D6).

## Project intake

When the user decides in conversation to start a project, the agent handles setup. The current session becomes the project manager and retains the conversation. The user does not need to select anything in the GUI (D150).

The agent uses a short checklist and templates for most items (D151):

- Establish the project identity and workspace.
- Associate the current session with the project.
- Prepare the shared charter and current work document.
- Set up the project records.

Base the steering templates on experience with GUI 2, including which decisions the user wants to influence. The manager adapts both documents and obtains the user’s approval for each project. Approval on an earlier project does not transfer (D153).

The manager maintains the design documents as the free-form conversation progresses. The shared practice includes the initiation checklist above, a design method, document templates, thinking tools, reference examples and a production readiness checklist. Build on requirements traceability, simplicity principles and established design methods. The user and manager can adapt the practice. Keep what proves useful and drop unnecessary work (D152, D154–D156).

Use eight logical categories. Combine related material where convenient. Technical architecture remains the architect’s responsibility (D156).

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

Setup does not start the production coordinator or other factory roles. Before the architecture handoff, the project manager checks the consolidated design against the original discussion and agreed decisions. Independent handoff verification then selects passages that could show omissions, additions or changes of meaning. The manager compares the passages, resolves discrepancies, refers substantive open questions to the user and prepares the first architecture assignment (D157, D158).

The user authorizes production in conversation. The project manager then submits the first architecture assignment. The system starts the production coordinator and the architect. Agreement on the assignment’s scope alone does not start production (D164, D167).

The architect needs enough information to design the structure of the whole project in one initial job. Modules and interfaces can be refined later. Detailed functional design and implementation planning proceed in waves (D41, D42, D61).

## Project manager

Start with one interactive project manager per project. The manager works with the user on design, answers questions, checks decisions with the user and makes sure the project delivers the intended outcome. The manager can consult any project agent directly. Reconsider sharing the manager across projects based on experience (D140, D142–D144).

Closing the terminal disconnects the user, not the manager (D209). The same manager continues in the background, receives messages and acts within its delegated authority. Reconnecting shows the same conversation, including activity while the user was away. Only an explicit owner kill stops the manager by intent. Pausing production is a separate operation and still suspends autonomous activity.

The production coordinator runs daily factory operations and resolves routine problems independently within its authority. It has no direct contact with the user. Its persistent session and context are separate from the project manager’s so production can continue during design discussions (D74, D139, D142, D143).

Both agents consult the same project records and operational information. The project manager answers directly when these sources suffice, asks for clarification as needed and communicates user decisions for action. The coordinator can consult the agreed requirements, design, decision rationale, original discussion or project manager. Avoid routinely forwarding whole conversations, which can include ideas the user has not approved (D141–D143).

Both roles use one charter and one current work document. The manager maintains objectives, scope, priorities and decisions with the user. The coordinator maintains operational progress and reports relevant changes (D132, D148).

Use written defaults that each project can override in its charter (D138, D145):

- The manager reviews the architecture, functional design and overall implementation plan. It can change implementation order, commission experiments, pause affected work and resume it when the problem is resolved. It assesses significant departures from the agreed design.
- The coordinator maintains capacity, allocates resources within the project allowance, adjusts operational settings, answers routine questions and coordinates investigations of integration failures. It can commission routine corrections within the agreed design.
- The coordinator can ask the manager for advice. It refers unresolved problems, questions of user intent, possible design changes and decisions outside its authority to the manager. It passes along worthwhile improvements it encounters during ordinary work.
- A separate factory function will identify improvement opportunities later. The manager evaluates proposals and presents and discusses worthwhile improvements above the quality floor with the user (D128, D146).
- Obtain user approval before changing agent instructions, prompts, harness behavior, agreed architecture, functional requirements, project scope or objectives, or increasing the project’s resource allowance.

The coordinator handles routine events and scheduled reviews of production health and efficiency. The manager handles selected events and need not review project direction frequently. Suspend autonomous activity when a project pauses or stops. Review intervals and resumption rules remain open (D130, D147).

Keep objectives, requirements, authority, priorities, significant decisions and current management concerns in context. Let the manager query progress, active work, dependencies, resource use, metrics and open issues. For investigation, provide access to code, agent conversations, detailed designs, execution logs and historical evidence (D2, D133).

Configure cache refreshes separately for each role and independently of reviews. The default refresh interval is 55 minutes. Which roles start with refreshes enabled remains open. Combine calls when both are due and avoid an extra refresh if normal activity refreshed the cache. Later, replace fixed timing with a cache tracker that accounts for the model and harness (D135–D137, D147).

The coordinator judges whether to investigate a production stall or suspend routine reviews during inactivity. The manager assesses project-level inactivity. Keep the sessions when the caches expire (D130, D134, D147).

## Software and agent responsibilities

Apply the north star to each operation. The owner accepted this division on December 22 (D197–D198). The software preserves the work and enforces the constraints necessary to carry it out. Agents decide how to use those capabilities.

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

A **stage** delivers a capability with acceptance criteria. A **ticket** gives an implementer a checkable part of that work. A stage can span several modules. Each role makes decisions within the agreed scope and design. Its method is guidance. Its responsibilities and handoffs are agreed (D21, D22).

| Role | Decisions within scope | Handoff |
|---|---|---|
| Architect | Use the user’s design, quality goals and likely changes to define components and deep modules. Design interfaces separately. | Give the designer assignments identifying the requirements, modules and interfaces involved. |
| Designer | Turn assignments into stages. Define what each capability does and how to tell when it works. | Give the planner the stages, functional designs and acceptance criteria. |
| Planner | Plan the sequence, dependencies, parallel work and verification across tickets. | Prepare short work orders close to execution and identify which can proceed independently. |
| Implementer | Choose how to build the assigned behavior within the agreed interfaces. | Deliver the working change and verification results. |

## How jobs start

Think of handing work to a capable colleague. **The assignment itself is the prompt** (D199). Supply the relevant context and tools with it. Do not require a separate role prompt that repeats the work (D195, D197–D198).

For example, the system launches the architect with the authorized assignment. The architect does the design work, compares the two interface proposals and ends the turn by handing the architecture and functional design assignments back to the system. The system records the handoff for manager review. When the manager releases an assignment, the runner can start the designer. It does not choose the better interface or direct the architect’s reasoning (D19, D22, D61, D75).

Favor a shared runner. Check eligibility when relevant state changes, a worker exits or the factory starts or restarts. Keep runners independently changeable (D33, D36, D58, D62, D67).

The runner looks for pending jobs. Check that any dependencies are complete and that the role has capacity if a limit applies. For many jobs, pending status alone may suffice. The runner claims the job so another runner cannot start it, loads the predefined role and instructions, starts the agent with its inputs and records the outcome (D36, D59).

A process-held lock indicates local ownership. Execution status shows whether the worker is working or waiting. Either way, it keeps the claim. Check assigned work periodically and wake an agent to investigate apparent inactivity. The user suggested about once a minute as the check interval. Inactivity alone does not call for stopping the worker (D67, D68).

Recover without losing work or starting the job twice (D63). A local lock prevents concurrent owners. It cannot tell whether a submission succeeded just before a crash. That case needs investigation before a retry.

Within a role, prefer one runner and one model that retains context. Give the agent the objective, high-level guidance and established practices. Let the agent coordinate internal steps without a separate trigger for each step. Avoid additional agents when the agent can do the work itself (D60).

Keep each role’s behavior separate from dispatch. A change to the planner’s sizing guidance should require one instruction edit. Changing the model for one role should take one setting change without edits to prompts, other roles, ticket formats or dispatch. The user retains approval over agent instructions (D30, D32, D138, D169, D180).

## Delegated sessions

Use a small delegation command to start Freehand sessions and collect results or failures (D69, D162). The initial headless checks used scripted replies, not the full delegation process. Give each session a narrow assignment and instructions for starting, working and signing out. Keep the sign-out check simple. For an implementer, compare the receipt with the recorded submission, not Markdown formatting. A missing sign-out does not erase a submission. Investigate before retrying; do not add a separate reminder mechanism (D70, D178, D197).

Use one message link from any session to any other session (D206). The sender addresses a session and supplies a message. The recipient gets it as if the user opened that same session and typed it. An idle session wakes; a busy one receives the message at the same safe input boundary as typed text. The system’s template identifies the message as coming from an agent, not the user. Delivery does not depend on the recipient’s role, the subject or the existence of another job. The existing session identity, pause and delivery rules still apply.

Any agent on a project can message any other. The software does not restrict it; guidance says how to use messages, whom to contact usually (D165) and to use them only when necessary (D213, D214). A worker asking the original planner a question and a manager consulting the original architect use the same mechanism. Neither message creates a job or grants user authority. Retain sessions for follow-up; the user mentioned 12 to 24 hours but the exact period remains open (D72).

## Architecture handoff

In the manual simulation, a factory builds GUI 2, including its interface and factory. Assume production is authorized only for this exercise. Start with one pending architecture job and no downstream jobs. Intake is separate. The examples below describe information exchanged, not required files or an approved product breakdown.

When choosing module boundaries, keep together responsibilities that change together (high cohesion). Minimize what independently evolving parts need to know about each other (loose coupling). Check what decisions each interface hides and how much work it provides. Add abstractions for concrete needs (D57).

When comparing module structures, ask: If several actors implemented different features at the same time, where would they repeatedly need to change the same code or documents? (D88, D90)

Give each decision one owner. Use the module map and requirements traceability to connect each feature to the modules, settings, agent instructions and checks that implement or use it. Point to the authoritative source of a changing value. Where the same fact appears elsewhere, make those locations easy to find. Start without a separate registry (D83, D86).

Establish the project structure early. Refine modules and interfaces as needed (D42). Recommended sequence (D34): establish quality goals and likely changes, map domains, compare component structures, select one and define its modules. Write the interface assignments. Compare the returned proposals, consolidate the architecture and issue functional design assignments. Keep the assignment template below at its current size (D37). Establish architecture checks and test the architecture against a working implementation when available (D8).

Make the architecture available to the designer. The project manager checks alignment before releasing affected assignments (D23, D75). Start with one active functional designer per project. Process assignments in sequence so each can use a fresh agent with focused context. This limit applies only to functional design. It leaves interface comparisons separate and allows planning and implementation on completed designs to proceed concurrently. Parallel functional design remains an option for later (D35, D38).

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

The architect delegates two independent interface proposals to two subagents or their equivalent within one architecture job. Both receive the same architecture, module responsibilities and relevant documentation. The same architect evaluates both proposals on the same scenarios, records the choice and continues with the architecture. Use the delegation command. Claude Code and Codex are possible reference patterns. The prompt template remains open (D8, D31, D34, D61, D69).

1. **Caller-first design:** Identify who uses the module and what they need to do. Compare how each alternative handles those tasks.
2. **Information hiding and deep modules:** Provide substantial functionality through a simple interface. Hide internal decisions from callers.
3. **Least surprise:** Make the effects and failures of each operation predictable to callers.
4. **Scenario-based evaluation:** Try a likely change against both designs. Compare what callers must know and which other modules would need edits.

## Architecture checks

Recommended approach (D51): use language visibility rules and automated checks for permitted dependencies, published interfaces and dependency cycles. Review whether each responsibility has a clear owner, simple interfaces hide implementation details and related work stays together in independently changeable modules. If the project adds separate architecture reviews, the user favors a schedule or an event trigger (D52).

## Functional design

Turn the agreed design and architecture into the simplest set of coherent, independently deliverable capabilities that meet the requirements. Use these steps as guidance (D39):

1. **Understand** the assignment, user’s goals and architectural boundaries. If the user-level design leaves a product decision unresolved, refer it to the user.
2. **Trace** how a user or another component would use the capability.
3. **Slice** the work into stages and identify dependencies between them. Try user story mapping: group related user activities and identify what each stage makes possible (D40).
4. **Specify** upcoming stages in rolling waves. Outline the whole functional area early. Later passes can be separate design assignments. Define behavior and acceptance criteria, adding representative scenarios where they clarify behavior (D42, D43).
5. **Check** the result against the user’s requirements, architecture and simplicity principles before handing it to the planner.

## How to divide work

For each project, show the user an example slice and confirm the approach. Prefer **vertical slicing**: deliver a useful result through all the parts it needs. When the end use is uncertain, it can make more sense to develop and refine a building block first (D24).

Favor work across stages when it lets implementers proceed independently. Different stages can share a dependency, and tickets in the same stage can be independent. To reduce merge conflicts and rework, favor independently changeable modules with clear interfaces and little shared state. Use current dependency information and consider which parts of the code each ticket will change (D25, D87).

The planner’s initial guide is 30–60 minutes per ticket, not a deadline (D20, D27). Consider larger tickets when work finishes well below the guide and smaller ones when excessive size hurts quality. The coordinator handles operational settings. Changing the planner’s instructions requires user approval (D28, D30, D138, D145).

Scale the design detail and work breakdown to the size of the project and the change. Keep acceptance criteria at the level of the work they assess. Avoid dividing simple work into many small tickets. A stage can fit in one ticket. Related capabilities can share a ticket even when designed separately (D76, D77).

Keep related work together when one implementer can complete and verify it effectively. Split when that improves delivery, parallelism, quality or manageability. If the functional acceptance criteria suffice for the ticket, use them directly (D81).

## Implementation planning

The implementation plan is a collection of planned tickets. Each ticket becomes its own executable work order when the planner adds the details needed to start. Its identity stays the same (D41–D46). An executable ticket can still have unmet dependencies.

Suggested inputs for the walkthrough:

| Handoff | Inputs |
|---|---|
| Designer to planner | Stage, functional design and architecture references, acceptance criteria, functional dependencies, scope and constraints |
| Ticket preparation | Planned ticket, stage design, architecture and interfaces, current code, completed and ongoing work, planner instructions |
| Planner to implementer | Executable ticket, relevant functional design, architecture and interfaces, development principles, codebase, development environment and implementer instructions |

The functional designer checks the design against the requirements and architecture and submits a planning job with the design and its requirements traceability matrix. The manager uses the same alignment review as for architecture before releasing affected planning work. The runner handles execution (D78, D80).

Start with one persistent implementation planner per project. Establish whether planning throughput limits progress before adding planners for capacity. Predetermined system rules decide when to request work. The planner prepares the work on request, without a deadline from the trigger (D45, D46, D79, D82).

Suggested planning method: understand the design and existing code, divide the work into coherent units, organize dependencies and parallel work, specify upcoming orders, then check coverage, scope and feasibility.

| Level of detail | Ticket contents |
|---|---|
| Planned | Identity, title, brief description, dependencies and rough size |
| Executable | All planned fields plus the detailed assignment, current implementation context, specific scope and boundaries, and verification expectations |

Keep the work breakdown, dependencies and execution order reasonably stable. A vertical stage can include work grouped by technical responsibility. The planner can report when no more independent work is available (D87–D89).

When first dividing the work, look for parallel work across functional areas. Distinguish dependencies the work requires from those introduced by the proposed sequence. Consider doing work that unlocks several independent tickets early. Check for likely overlap in code, tests and documentation. Keep related changes together when splitting them would cause unnecessary coordination or rework (D91).

Work in rolling waves. Add executable details as close as practical to the start of implementation. Check completed work, including unmerged changes, work in progress and available interfaces. Revisit the plan’s assumptions and the difficulty of the remaining work. Aim to avoid rework and shorten the time to landing, accounting for ticket content and how the work is divided.

Start with a simple replenishment rule based on implementation capacity and tickets that implementers can take together. The quantity and trigger threshold remain open. Aim to cover expected demand during preparation. Draw on independent work across stages and prepare orders close to use to reduce rework if assumptions change. The user favors telling the planner roughly how many additional tickets are needed and why, with discretion to keep related work together. Treat GUI 1 durations with caution (D45, D82, D84, D92).

The designer identifies dependencies between capabilities. The planner determines implementation dependencies and checks that the work covers the stage without expanding its scope. The planner and implementer share detailed test design.

Proposed verification handoff: the planner identifies where and when to verify each part and the combined result. The implementer chooses technical checks for the current ticket. Independent QA can exercise the original acceptance scenario.

The planner checks the plan against the functional design and architecture. The manager reviews the overall plan when first established or materially revised. Routine tickets need no separate approval. The coordinator handles non-blocking ticket sampling. The user suggested adjusting the frequency based on the observed error rate (D95, D145).

Keep the work order short. State the objective and scope. Link to the relevant requirements, functional design, architecture, interfaces and acceptance criteria. Include only context from earlier work that helps the implementer. Which dependencies to show remains open (D98).

## Implementation environment

Use a separate Git worktree per implementation ticket and manage storage as volume grows. The implementer can read the entire project. Its assignment and the agreed architecture determine what it can change. Start with minimal context. The planner considers overlap, but initially the implementer needs no separate briefing on other workers’ expected changes. Revisit this if rework warrants it (D87, D98–D100).

Keep the development environment available throughout the assignment. Allocate compute for substantial builds and checks separately when needed. A worker can edit on one machine and run a check on another. Where possible, let the implementer request the operation and leave placement, caching, resource allocation, output collection and cleanup to the infrastructure. The first deployment need not distribute the sessions themselves (D102). Account for limited disk space when sharing tools and caches, staging inputs and retaining outputs (D104).

Allow lightweight shell operations and small checks in the worker’s environment. Favor the pool for larger tests and similar work to avoid overloading the Mac. Keep the infrastructure details the implementer needs to a minimum. Avoid intercepting and classifying every command (D105).

Provide general command execution. Each project can define convenience commands for common operations and improve them as needed. For example, a project can name its standard checks while an implementer can still run a specific test directly through the same execution interface (D106).

The implementer waits for the result by default. Through the same interface it can request asynchronous execution, receive a reference, continue working and get a completion notification. Each result identifies the version checked. Later changes are not automatically covered (D108).

Return a concise outcome with duration, counts where applicable, failures and short relevant error messages. Give references to the full results and log so the implementer can retrieve details when needed (D107).

## Implementation

When a ticket is eligible and capacity is available, the runner claims it, selects the model and execution settings, creates the implementation environment and starts a fresh implementer with the ticket and role instructions. The runner monitors execution (D97). An individual execution list, if used, stays separate from the shared steering documents (D56).

Suggested method: understand the assignment, investigate the existing code, design the simplest solution, implement, verify, simplify and submit (D47). Justify permanent tests before writing them (D9). Disclose any independent refactoring so it can be checked (D48).

Implementers organize files by responsibility within each module. Separate responsibilities that can be understood and changed independently. Keep the public interface independent of the file layout. Code review checks that each file groups related responsibilities (D51). Suggested guidance: split files without creating extra modules or abstractions solely for the split. Treat file size, frequent changes and merge conflicts as signals. Avoid a fixed line limit.

When changing a rule, trace it from its owner to affected consumers and check the observable result. For example, after changing the replenishment policy, inspect the request and instructions the planner actually receives (D86).

Use `dev submit` to identify the ticket and submitted code version, record the report and send the change to integration. The system collects available evidence automatically, including the code changes, for which the user suggested the Git diff. The implementer supplies the information requiring judgment (D109).

Submission template (D53): ticket reference, changes, verification results, permanent tests and their justification, refactoring performed, known limitations and unresolved issues. Temporary checks do not automatically become permanent tests (D10).

Submission ends active work and releases the implementation slot. Retain the session and work for possible corrections. For ordinary corrections, resume the original implementer immediately where possible. Keep the ticket identity and distinguish successive attempts. When selecting the next work for integration, generally give corrections priority over new submissions (D110, D112, D113, D117).

A correction can start even when all ordinary implementation slots are occupied. Count active corrections when deciding whether to start new tickets (D116).

| Question or decision | Who handles it (D49, D138, D145, D165) |
|---|---|
| Implementation details and refactoring within scope | Implementer |
| Assignment question or changed assumption | Ask the planner directly. |
| Routine production problem | Production coordinator |
| What the user intended | Project manager, consulting the user as needed |
| Incomplete functional design or a proposed change to an interface | The designer or architect supplies the relevant expertise. Refer significant departures to the project manager. |
| Change to agreed architecture or user requirements | User approval required |

Notify the recipient on referral. A message alone neither starts a job nor changes ticket state (D50, D53). If an answer is needed to continue, the implementer asks and registers a wait, retaining the assignment until the reply resumes it (D67, D165). Put this in the instruction, not extra guards (D194). D193 limits manager follow-up after an unregistered stop.

Suggested message: source ticket, subject, problem or question, relevant context and effect on current work.

## Alignment at every handoff

Compare each result directly with the high-level design written by or agreed with the user. Check for conflicts, missing or changed behavior, and additions beyond the agreed scope. Correct departures in the downstream work. Ask the user before expanding scope or changing the agreed design (D5, D23).

The architect submits a requirements traceability matrix with its self-check. For each requirement, identify the design response, assessment, rationale and evidence. A reference can suffice for a match. For departures, explain the constraint, alternatives, cost of preserving the requirement and recommendation. Link directly to the supporting file or other evidence wherever possible (D64, D65, D73).

Use one continuous project manager session. The intended compaction limit is 1 million tokens (D74). The effective limit depends on the selected model and harness and needs verification. The manager compares the architecture with the original requirements, then checks the matrix and supporting evidence. The manager can ask the architect for clarification. Review for departures, not for preferred alternatives (D66, D71, D75).

| Finding | Manager action |
|---|---|
| Meets the requirements | Release the relevant assignments. |
| Unjustified departure | Return it to the architect for correction. |
| Evidence supports changing the design | Verify the reason and ask the user to approve the change. |
| Unclear requirement or insufficient evidence | Request clarification or investigation. |

Hold affected assignments until resolution. Other assignments can proceed if the architecture permits that separation. On revision, keep the same reviewer and check outstanding findings, effects of the changes and continued alignment. Reopen accepted decisions only for relevant changes or new evidence (D66, D75).

## Verification and feedback

Implementers verify their changes before submission. The merge queue checks the integrated result. Keep required checks fast and avoid repeating expensive checks that add no information. Heavier integration tests can run nightly or after a number of landings. The schedule remains open (D111). Independent QA follows the merge and does not block it. QA and code review have distinct responsibilities (D26, D29, D54).

| Activity | Inputs and work | Result |
|---|---|---|
| Implementer verification | Give implementers the requirements and the means to check their understanding. Verify the change against the ticket. | Submit the change and verification results. |
| Merge queue | Combine the change with the current main branch and run required integration checks. Use the compute pool for landing tests (GUI 1 D653, D654). | Land a passing change or report failures and conflicts. The queue makes no product or architecture decisions. |
| Independent QA | Use exploratory testing to compare the delivered capability with the user’s requirements, functional design, acceptance criteria and examples. Look for missing, incorrect or extra behavior and unnecessary complexity in use. Use the ticket and implementation report to identify gaps in prior checks (D120, D121). | Report requirements examined, checks performed, observed discrepancies, unverified behavior and conclusion. |
| Code review | Review related changes frequently. Compare code and disclosed refactoring with the original requirements, design, architecture and interfaces. Check necessity, simplicity, module depth, coupling, file organization, readability, ease of change and whether tests are necessary and effective (D121). | Report design departures, unnecessary functionality or complexity and defects or missing behavior found by reading code. Explain the effect and proposed improvement. Do not repeat functional QA. |

Suggested practice: run independent landing checks in parallel, review recently merged changes together and use early QA to assess ticket sizing (D28). For independent QA, derive expected behavior from the requirements before reading the implementer’s account.

Implementers and QA can use temporary checks. Before writing a permanent test, explain which requirement and behavior it protects, why failure matters and what existing tests miss. Assess findings before planning corrective work (D9–D16).

Record landing, complete the ticket when its acceptance conditions hold, update stage progress, release newly eligible work and free unnecessary workspace resources. The production coordinator checks the integrated capability against the stage’s functional acceptance criteria using the implementation and integration results. It requests additional verification where evidence is missing. It confirms stage completion when the criteria are met. The manager tracks overall progress. Changes to agreed design need user approval (D112, D166).

On integration failure, the system records the observed failure code. The investigating agent establishes and records the cause (D115).

Initially, each completed stage triggers functional QA of the delivered capability and code review of the related changes. Run both independently and in parallel. The manager can request an earlier or additional code review. Ticket completion alone does not trigger either check. Adjust coverage based on what the checks find (D96, D114, D118–D122).

QA considers the experience of whoever uses the capability, including another agent or software component. Distinguish speculative additions from behavior needed to meet a requirement, even if the requirement does not specify that supporting behavior (D122).

Both reviewers provide evidence and consequences. The coordinator assesses routine findings and decides what to correct, investigate, defer or dismiss within its authority. Refer significant departures to the project manager. Weigh simplification against its cost and consider optional improvements separately from acceptance. Dependent work can proceed during both checks. The manager decides whether a confirmed issue warrants pausing affected work (D123, D124, D145).

## Quality floor

Each role applies the relevant minimum conditions without numerical scoring (D127):

| Area | Minimum condition |
|---|---|
| Functional correctness | The implementation meets the agreed functional requirements and acceptance criteria. |
| Scope | The implementation adds no unjustified functionality beyond the agreed scope. |
| Architecture | Changes respect agreed module boundaries, interfaces and dependencies. |
| Simplicity | Significant mechanisms serve an identifiable need. No demonstrated unnecessary complexity materially impairs understanding or modification. |
| Maintainability | Responsibilities are identifiable. Ordinary changes do not require unnecessary changes elsewhere. |
| Verification | Required checks pass and permanent tests protect meaningful behavior. |
| Performance | The implementation meets applicable performance and resource requirements. |

A corrective finding identifies the unmet condition, evidence and practical consequence. Below the floor, the coordinator handles routine corrections and the manager assesses significant departures. When the work meets the floor, the manager discusses worthwhile improvements with the user. Otherwise accept the result without sending a review notification. A reasonable alternative alone does not require corrective work (D127, D128, D145, D146).

## Corrections

After integration, link a new corrective ticket to the original ticket or stage. The coordinator can assign a straightforward fix directly to an implementer. Prefer the original implementer when its retained context helps. Route larger changes through the planner or the appropriate design role. The implementer verifies the correction and submits it through normal integration (D125, D145).

Set the condition for closing a finding when accepting it. After the fix lands, the original reviewer checks the finding and directly affected behavior. Close it once that condition holds. Assess new observations separately. If the problem persists, return the updated evidence to the coordinator for routine matters or the manager for escalated ones. Where closure requires judgment, the manager decides against the agreed standard. The reviewer’s evidence informs that decision (D126, D127, D145, D197).

## First stage: setup and resume

The user closes a session, edits the checklist and resumes the project. The first manager request must contain both current documents in full (D2). Live edits can wait (D172, D173).

- **Architect:** Identify where project files, session identity and request construction meet.
- **Designer:** Treat establishing and resuming a project as one stage (D173).
- **Planner:** Keep related changes together if one implementer can verify them effectively.
- **Implementer:** Verify the session identity and the contents of the first request after resume.
- **Merge queue:** Check the combined changes before landing.
- **QA:** After merge, open a second session in the same folder and verify that resuming the project still restores the intended conversation and current files.
- **Code review:** Check whether startup and resume duplicate knowledge about the documents.

## Measurement and simulation

Start collecting detailed operational data early, assuming low cost. Reconsider difficult or costly collection. The user suggested iCloud if local storage becomes significant. Track key performance indicators and retain enough detail to investigate changes beyond the initial metrics. The simulation can follow later to vary parameters, compare throughput and test hypotheses (D93, D94).

Measure what each check finds, including checks before implementation. Drop checks that do not find significant issues (D96).

## Handoff review

This trace summarizes the preceding rules. Questions in the last column are unresolved. The review does not select a technical mechanism.

| Handoff | What starts the work and who acts | Success, failure or remaining question |
|---|---|---|
| Discussion to production | The manager checks the design, reviews independent evidence and prepares the assignment. The user authorizes production in conversation (D150–D158, D164). | The manager submits the first assignment. The system starts the coordinator and architect. Without authorization, the assignment stays unsubmitted. |
| Pending job to worker | The runner checks eligibility on state changes, worker exit and startup. It claims the job, starts or resumes the appropriate session and records the outcome (D36, D59, D63, D67–D72). | Investigate apparent inactivity and uncertain submission before retry. What is the delegated sign-out protocol and how long can a worker be recalled? |
| Architecture to functional design | One architect compares the delegated proposals, checks coverage and issues assignments. The manager checks alignment before affected work proceeds (D33, D61, D73–D75). | Return drift to the architect. Refer justified departures to the user. Release unaffected work where independent. |
| Functional design to planning | The designer checks the design and submits the planning job. The manager reviews the design before dependent planning starts (D78, D80). | A submitted job may still be waiting for release. Apply the same alignment and correction rules. |
| Plan to executable work | The persistent planner checks coverage. The manager reviews the first plan and material revisions. The system requests preparation; the planner elaborates existing tickets (D46, D79, D82, D92, D95). | No routine ticket approval. What happens when no more independent work is available? Does overall plan review hold any starts? |
| Ticket to submission | The runner starts a fresh implementer when dependencies and capacity permit. The implementer verifies the change and submits it once (D97–D110). | Route assignment questions to the planner, routine issues to the coordinator and questions about user intent to the manager. A waiting agent retains the assignment and resumes on reply (D165). |
| Submission to landing | Release the slot. The queue checks the integrated version and reports observed failures. An agent investigates cause (D110–D117). | A pre-merge correction keeps the ticket. Resume promptly and count active corrections when admitting new tickets. The coordinator arranges investigation if the failing ticket is unclear (D145). |
| Landing to capability | Record landing and release eligible work. The coordinator compares implementation and integration results with the stage’s functional acceptance criteria (D112, D166). | Request any missing evidence. Confirm stage completion when the integrated capability meets the criteria. Independent QA and code review follow. |
| Stage to feedback | Stage completion starts QA and code review in parallel. The coordinator handles routine issues, the manager significant departures (D122–D128, D145). | Continue dependent work unless the manager pauses it. A post-merge fix gets a linked ticket. The original reviewer rechecks the agreed condition. |

Operational settings such as ticket sampling, review intervals and batch size are separate from these handoffs. See current work for deferred choices.
