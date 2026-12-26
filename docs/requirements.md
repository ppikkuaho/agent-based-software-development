The principles behind this project are in [How we build here](principles.md).

## Vision

The user wants to direct several software projects through conversation, see what is happening and change direction while work continues. The factory should deliver the agreed software with little routine intervention, use limited compute efficiently and remain easy to change. Judge progress by working capabilities, the effort to change them and the rework they require. A large number of finished tickets by itself does not establish progress.

The first usable result is a project the user can start in a Freehand terminal from Claude Code, steer and resume. The factory is a subsequent capability. The eventual graphical interface should use the same underlying behavior. Its interactions are deferred. The project includes both the interface and the factory in one initial architecture assignment. After architecture, the user chose prepared-ticket delivery for the first handover.

## Conceptual design

The user tells an AI that they want a project. It hands their words over with `core new`, and the project manager begins with them. The project has an agreed purpose, a record of decisions, a charter and a current work list. A separate production coordinator runs daily operations. The two share project information, not a conversation. The manager can consult any project agent directly.

The user decides what to build and what authority to delegate. The manager checks that the project delivers the intended outcome. The coordinator handles routine issues within the agreed design. The runner starts eligible work. The professional decisions stay with the assigned role. A stage is a capability with acceptance criteria. A ticket is a checkable part of it. One ticket can deliver a whole stage.

## First use and acceptance

Keep setup and resume together in the first stage. In parallel, check that the existing pool and the merge handle both a passing and a failing Go change. The following walkthrough checks the terminal stage without requiring an autonomous factory.

| Action | Observable result |
|---|---|
| Ask Claude Code to start GUI 2. | An interactive Freehand session opens in a terminal window. No project setup form is required. |
| Explore an idea, then tell the AI to start a project. | The AI hands the user's words over with `core new`, which handles identity, workspace and records. The manager begins with these words. Neither exploration nor setup starts production. |
| Adapt the steering defaults together. | The user approves the charter and current work document for this project. The manager can distinguish an idea from a decision and explain which decisions the user kept. |
| Close the terminal, change a document and resume the project. Also exercise context compaction. | The manager receives both current documents in full on resume and after compaction. Verify contents in the requests, not only the agent's account of them. |

Check that the manager does not overwrite an unseen edit whenever it can save to a shared file. Test live updates separately: save twice during a tool call and check which revision the manager uses. The proposed first delivery does not depend on live updates.

Claude Code is the launch point. The user tells it, or another AI, that they want a project; it hands their words over with `core new`, and the manager begins with them in a conversation of its own. That does not require importing Claude Code transcripts into Freehand.

## Constraints and sources

- Use Go for the factory. The language for a later Mac interface remains open. Keep Freehand as the harness and extend it where necessary. Check the existing behavior against the requirement first. Separate headless sessions remain subject to practical delegation checks. Obtain user approval for specific changes to harness behavior.
- Use separate Git worktrees. Keep substantial builds and checks separate from the persistent working environment. Integrate the shared pool, use it for landing tests, limit load on the Mac and account for available disk space. Keep the systems usable under parallel changes. Hundreds of landings per day, possibly thousands, is a design ambition, not measured capacity or a release test.
- Collect inexpensive operating evidence early. Reconsider expensive collection. No fixed batch size or sampling rate has been selected. Do not assume a pool rebuild, a particular forecasting system or a simulation is needed before architecture.
