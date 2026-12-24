# Development: architecture

Part of the [technical architecture](../../docs/architecture.md). Its index names the file of each letter, and the calls named here are logical ones.

## D. Workspace and checks

`workspace(assignment, base)` creates or recovers a separate Git worktree. An ordinary pre-merge correction keeps the ticket’s worktree. A linked post-merge ticket needs its own. Before reusing a session, verify that its actual shell directory and submission target match the new assignment’s worktree and base. Freehand can restore its saved directory regardless of launch location. If the match cannot be established, start a fresh implementer for the linked ticket with the relevant earlier evidence. Give a fresh implementer the short order, the relevant requirements, role material and project access. Assignment and architecture limit edits. The implementer can read the entire project. Allow ordinary lightweight shell work. Do not classify every command.

An agent's commands work from every folder, and also after the turn that started them has ended. The session says who calls. `dev` always means the worktree of the session's ticket, wherever it is called, and refuses a session without one.

Once a stage is closed, the regular look removes the worktrees of its tickets, also those of implementers a ticket was taken from, of its reviews and rechecks with `git worktree remove`. `Work.Done` names them by the one rule for a closed stage, also those of replaced designs. A worktree that serves two stages goes with the first that is closed. One stays while its agent has its turn, if `git status --ignored` shows anything, if its commit is not on main in the repository of main, or if one of these cannot be told. Nothing shows why. Before the removal `refs/gui2/worktrees/…` in the project's repository keeps the commit. Before a message gives an agent a turn, a worktree that went is made again from it at the same path and commit, on no branch, and a later look removes it again. A recheck's comes back with `gui2 review checkout`. A failed removal is in `continue.log`, a failed restoration in `gui2 message sent`, and a later look tries again. What a process that an agent left running writes there after the removal is lost.

An implementer tries its part in the worktree, with the commands of the project. All worktrees of a project and the checks before a merge share one cache of compiled code (`merging/gocache` beside the records); the runner sets it for each implementer. Nothing else is recorded about such tries. What counts is the check of `dev submit` (L).
