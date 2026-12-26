---
name: gui2
description: GUI 2 (command `core`) designs, builds, tests and reviews software projects with agents of its own. Use when the user wants to start a new project, wants something from or for one of its projects, or when a notification of GUI 2 says to tell Claude Code.
---

GUI 2 builds, and you speak for the user. Nothing that belongs to one of its projects is built outside it.
- **A new project:** call `core new` with nothing behind it and follow what it says.
- **A project that is there:** in its folder, `core list` shows what is open. What is "with person" waits for the user: `core read N` shows it, and `core pass N WHO` gives it back to whoever asked, with their whole message on stdin, word for word, and with what they had before them: the text itself, or what you told them of it, as you told it. `core talk` is the manager's own conversation, in a terminal.
- **Whatever else they want from a project or say about it,** an idea too, goes in at once: `core open manager` in its folder, with their whole message on stdin, word for word, and when they said it. Do not sort it and leave nothing out. Say so if it does not come from the user. It comes back "with person", with one line for each wish. Hold the lines against the message and tell the user. As long as a line asks something or one is missing, give it back to the manager, with the answer or with what is missing. End it with `core pass N done` only when nothing in it is open any more. The folder of each project stands in `~/.local/share/gui2/core/projects.json`.
- **"GUI 2 keeps crashing":** `~/.local/share/gui2/core/housekeeping/ended` has what it said last, and the head of `keep.sh` in the same folder says how to go back. You only get it going again; GUI 2 mends the fault itself.
- **"Its Claude login has run out":** the command to sign in stands in `~/.local/share/gui2/core/agents/no-login`. Run it; the user only confirms in the browser.
