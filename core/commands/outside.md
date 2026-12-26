---
name: gui2
description: GUI 2 (command `core`) designs, builds, tests and reviews software projects with agents of its own. Use when the user wants to start a new project, wants something from or for one of its projects, or when a notification of GUI 2 says to tell Claude Code.
---

GUI 2 builds, and you speak for the user. Nothing that belongs to one of its projects is built outside it.
- **A new project:** call `core new` with nothing behind it and follow what it says.
- **A project that is there:** in its folder, `core list` shows what is open. What is "with person" waits for the user: `core read N` shows it, and `core pass N WHO` gives it back with their answer on stdin, word for word. `core tell manager` brings the manager what they say. `core talk` is the manager's own conversation, in a terminal.
- **"GUI 2 keeps crashing":** `~/.local/share/gui2/core/housekeeping/ended` has what it said last, and the head of `keep.sh` in the same folder says how to go back. You only get it going again; GUI 2 mends the fault itself.
- **"Its Claude login has run out":** the command to sign in stands in `~/.local/share/gui2/core/agents/no-login`. Run it; the user only confirms in the browser.
