# Project: architecture

Part of the [technical architecture](../../docs/architecture.md). Its index names the file of each letter, and the calls named here are logical ones.

## P. Project establishment and access

`gui2 start` opens Freehand interactively from Claude Code. The user explores freely. No import of a Claude Code transcript is required. On the user's decision, the agent calls `gui2 establish` (`Establish`). It creates the project records and steering drafts and associates the existing conversation as manager. It returns the project, workspace and record locations. After an interrupted setup, a repeat finishes the missing steps without overwriting existing files. Conflicting bindings and unrelated files are reported. There is no setup form, and no production job.

A local file binds the project's name, canonical workspace, Freehand home and full session ID. An agent's shell has the session directory in `FREEHAND_SESSION`, and `sessions.Current` checks it against the session's own files. The ID is that of the session directory, not the model provider's cache ID. Binding a project does not itself retarget a shell launched elsewhere, so the bound absolute paths are used. Trust settings and inherited instructions do not come along to a new workspace.

`Open` supplies the same binding to any client and repairs nothing. `gui2 resume` lets production go on and starts the conversation by its full ID. A missing or mismatched session is reported. It never continues the most recent session or silently replaces the manager, because a search in the folder cannot tell which conversation is the manager's.

The new project gets editable templates (`internal/project/templates.go`); its `practice.md` has the initiation checklist, design method, example and readiness check. It also gets `docs/principles.md`, the text of GUI 2's own built in by `docs/principles.go`, unless it has one. That file holds the development principles, so the draft of the design has no heading for them. Maintain all eight categories as discussion proceeds. The decision record links the user's words and date to the proposal, scope, rationale and any superseded decision. Record approval of this project's charter and current work separately from ideas. Keep plans, roadmaps and individual execution lists outside steering. Archive completed items only after communicating completion and once they no longer help discussion. Preserve access and keep doubtful items visible. Upkeep instructions stay outside the charter.

## S. Delivery to the manager

This is the part of the steering files: reading and saving them. How they reach the manager is in [Sessions](../sessions/architecture.md).

`ReadSteering` returns the text and revision of both files, read twice so that half an update is refused. `ForRequest` returns the same for the conversation that builds a manager request, and nothing if it has no project yet. Sessions decides when the manager needs both anew. `Edited` compares the files with the revisions that the manager knows. An edit does not start a turn.

**Write boundary.** The user edits in an ordinary Markdown editor. The manager saves with the tool `save_steering`, which hands over the complete new text. Only the manager can: `SaveForManager` finds the project by the manager's conversation. `Save` compares the version that the manager has in its context with the live file immediately before it replaces the file. If they differ, it returns a conflict: the other edit stays, and the manager's text is kept beside it for reconsideration. A fresh reread is never taken as proof that the manager saw the contents. A successful save returns the revision of exactly the text written, and only that revision is not reported to the manager as an edit. An edit by anybody else is new information for the manager, never proof of a user's decision.

GUI 2's own saves wait for each other. A direct external writer can still race the last comparison and replace, or change a file just after it was read for a request: a plain filesystem guarantees no transaction with such an editor. So the comparison protects against an edit made before the save, not against every write at the same moment. Who made an arbitrary write in a shell cannot be told from its time. No special editor is required of the user.
