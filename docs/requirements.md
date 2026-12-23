## North star

**Simple machinery for sophisticated agents and sound software architecture are equally important** (D185, D198, D202).

**How little software do intelligent, capable agents need to operate this factory effectively?**

> We control the system through agents. We don’t control the agents through the system.

Build a simple system operated by sophisticated agents. Assume they are already highly capable and reliable. Give them the context, tools and delegated authority to do their work. They decide how to do it and tell the system what to pick up next. The owner designs the agents. Keep interventions minimal: the more capable the agents, the less the software should prescribe (D195, D197–D198).

**Give agents simple primitives they can combine for purposes we did not anticipate** (D206–D207). A primitive is one useful action with a clear result. The agent supplies what it wants done, not the steps the software must take. The agent decides why, when and how to combine actions. The software does the operation reliably and hides the mechanics.

For example, send a message to a session. Supply the recipient and text. The system delivers it like typed input and marks it as coming from an agent, not the user. A new reason for contacting that session should need no new command, wake path or role-specific code. Asking a question and reporting a decision use the same link. A message is not itself an authorization.

**If the agents were considerably more intelligent tomorrow, how much of the software I'm building today would become unnecessary?**

Use this question to challenge complexity today. The assignment serving as the prompt is one handoff detail, not the guiding principle (D199, D202).

**Deep modules, simple interfaces.** Give each changing rule one owner. A module should do substantial work while asking the caller to understand very little. Keep related decisions together and hide them so other parts can change independently and in parallel. Trace a change across the component boundaries: changing how a check runs should not require editing the planner. Under time pressure, reduce scope rather than compromise the architecture (D32, D57, D86–D87, D185, D202).

## Vision

The user wants to direct several software projects through conversation, see what is happening and change direction while work continues. The factory should deliver the agreed software with little routine intervention, use limited compute efficiently and remain easy to change. Judge progress by working capabilities, the effort to change them and the rework they require. A large number of finished tickets by itself does not establish progress (GUI 1 D640–D641, D650–D658; GUI 2 D55, D85–D94, D129, D158–D160).

The first usable result is a project the user can start in a Freehand terminal from Claude Code, steer and resume. The factory is a subsequent capability. The eventual graphical interface should use the same underlying behavior. Its interactions are deferred. The project includes both the interface and the factory in one initial architecture assignment. After architecture, the user chose prepared-ticket delivery for the first handover (D41, D42, D158–D161, D174).

## Conceptual design

A conversation can become a project. The project has an agreed purpose, a record of decisions, a charter and a current work list. The original conversation continues with the project manager. A separate production coordinator runs daily operations. The two share project information, not a conversation. The manager can consult any project agent directly (D139–D145, D148, D150).

The user decides what to build and what authority to delegate. The manager checks that the project delivers the intended outcome. The coordinator handles routine issues within the agreed design. The runner starts eligible work. The professional decisions stay with the assigned role. A stage is a capability with acceptance criteria. A ticket is a checkable part of it. One ticket can deliver a whole stage (D21–D24, D32, D36, D76–D81).

## First use and acceptance

Keep setup and resume together in the first stage. In parallel, check that the existing pool and merge queue handle both a passing and a failing Go change (D173). The following walkthrough checks the terminal stage without requiring an autonomous factory.

| Action | Observable result | Source |
|---|---|---|
| Ask Claude Code to start GUI 2. | An interactive Freehand session opens in a terminal window. No project setup form is required. | D150, D159, D160 |
| Explore an idea, then decide to start a project. | The agent handles identity, workspace, records and session association. The same Freehand conversation continues as the manager. Neither exploration nor setup starts production. | D17, D150–D152 |
| Adapt the steering defaults together. | The user approves the charter and current work document for this project. The manager can distinguish an idea from a decision and explain which decisions the user kept. | D1, D5, D132, D138, D153–D156 |
| Close the terminal, change a document and resume the project. Also exercise context compaction. | The manager receives both current documents in full on resume and after compaction. Verify contents in the requests, not only the agent's account of them. | D2, D160 |

Check that the manager does not overwrite an unseen edit whenever it can save to a shared file (D171). Test live updates separately when supported: save twice during a tool call and check which revision the manager uses. The proposed first delivery does not depend on live updates (D172).

Claude Code is the launch point. D150 concerns the conversation in which the user establishes the project. The record does not require importing Claude Code transcripts into Freehand.

## Development guide

Apply these practices at the level of the work. Make a short commitment in the existing plan, for example, “I will deliver ___, leave ___ unchanged and check ___ by ___.” At handoff, compare the result with that commitment. Cite the work or check that shows it, and disclose any gap. The examples below are guidance, not new approval steps (D21, D47, D163, D168).

### Development approach

- Apply YAGNI (You Aren’t Gonna Need It) and Simple Design. Deliver the smallest useful behavior that satisfies the assignment. Add a mechanism when a present need justifies it. Give the implementer a clear objective, boundaries, relevant examples and access to the project. Leave ordinary implementation choices to the implementer (D11, D21, D47, D60, D98–D100).
- Work in usable increments. Outline the whole functional area, specify near-term behavior, and add ticket detail near execution. Keep related changes together when splitting them increases rework. Show the user an example of the proposed division of work (D24, D41–D46, D81).
- Keep the agreed design stable. Compare each handoff to the original intent. Correct drift. Refer evidence for changing an agreed decision to the user (D5, D23, D65).

#### Check the scope

Start with a user action and the result that would satisfy it. Name any nearby work that could be mistaken for part of the task. For example, “I’ll show that the resumed project receives the edited charter. I’ll leave the graphical panel for later.” Before handoff, point to the need for each substantial addition. Remove speculative work and raise any conflict with the original goal.

### Design and change

- Group responsibilities that change together. Hide decisions behind small interfaces that do substantial work. Give each rule one owner. Trace its effects to callers, tests and instructions, then check an observable result (D57, D83, D86).
- Design interfaces from the caller's tasks. Compare two independent proposals on the same scenarios. Identify where simultaneous changes by different actors would require repeated edits to the same code, tests or documents (D31, D61, D87–D91).
- Keep role policy separate from job execution. For example, changing ticket sizing guidance should not require a new ticket format or a runner change. Apply the project's approval rules to instructions and harness behavior (D30, D32, D138).

#### Trace a change

Name the decision owner, a caller and a likely change. Trace that change through both interface proposals when designing an interface, or through the existing code when modifying one. For example, if ticket sizing changes, check the order the planner receives. Explain any edits needed outside the owner, including shared files another actor might be changing.

### Implementation

- Follow consistent coding conventions so a fresh implementer can work in unfamiliar code. Apply offensive programming inside trusted boundaries: rely on established contracts, expose programming errors promptly and handle expected external failures at the boundary (December 13 design discussion, D11).
- Practice continuous refactoring. Make local simplifications within the assignment and disclose them. Plan broader refactoring separately. State the actual difficulty, who encounters it, what would improve and the cost of the change (D13–D16, D48, D51).

#### Review the diff

Identify the local convention and the boundary where input can fail. For example, handle a missing external check result where it enters the system. Review the diff for repeated validation of the same internal guarantee, unrelated edits and unnecessary abstractions. For a refactor, run the same behavior check before and after and disclose what moved.

### Verification

- Exercise the delivered behavior through a stable public interface. Use temporary checks freely. Before adding a permanent test, name the requirement, consequence of failure and gap in existing coverage. Prefer the least costly test that detects the failure and survives changes to internals (D9–D12, D29).
- Use continuous integration. Check the submitted version and the combined result. Keep required checks fast. Reuse evidence only when it covers the relevant inputs. Leave heavier checks on a separate schedule. Track useful findings and remove checks that do not earn their cost (D96, D107–D111).
- Apply the quality floor. Set the closing condition when accepting a finding. Recheck that condition and affected behavior. A preference for another implementation does not justify another correction (D125–D128, D145).

#### Demonstrate the result

State what would fail if the behavior were missing. Run the check and inspect the output. For steering, change the charter while the session is closed and inspect the first manager request after resume for the full revision. A successful resume alone cannot prove delivery. At submission, link the result to the version tested, explain any permanent test and name what remains unverified.

## Constraints and sources

- Use Go for the factory. The language for a later Mac interface remains open. Keep Freehand as the harness and extend it where necessary. Check the existing behavior against the requirement first. Separate headless sessions remain subject to practical delegation checks. Obtain user approval for specific changes to harness behavior (GUI 1 D657; D69, D138, D159, D162).
- Use separate Git worktrees. Keep substantial builds and checks separate from the persistent working environment. Integrate the shared pool, use it for landing tests, limit load on the Mac and account for available disk space. Keep the systems usable under parallel changes. Hundreds of landings per day, possibly thousands, is a design ambition, not measured capacity or a release test (GUI 1 D653–D658; D85, D87, D99–D108).
- Collect inexpensive operating evidence early. Reconsider expensive collection. No fixed batch size, replenishment threshold, sampling rate or broader review schedule has been selected. Do not assume a pool rebuild, a particular forecasting system or a simulation is needed before architecture (D92–D96, D103, D158).
