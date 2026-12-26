# The Interface

## What it is for
The Interface (`core/commands`) is how agents, and an AI that speaks for the user, talk to GUI 2: the `core` commands. It hides who is calling and for which project, how a command reaches the running program while that is being exchanged, and which parts a command needs. It keeps no records. What it promises the other parts stands in the comments of its door, `commands.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes.

| Fixed | Who checks it |
|---|---|
| What `barrier.py` says, and what the user looks at, needs their yes. The commands' other words are decided in GUI 2. | `TestBarrier` for the refusal in `barrier.py`; otherwise the regular look |
| The exit is 0 only if what was asked for has happened: agents write `core run '...' && core hand-in`. | `TestRunNeverLeavesAnAgentWaiting`, `TestASlipIsRefusedAndNothingIsDone`; for a new command the regular look |
| A waiting command is an old program asking a new one. So its question, such as `run wait 57 ...`, and the fields of `Request` and `Answer` have to be understood by the version before and the next. | `core/trial.py` with the version in use, before a new one replaces it; not the check of a change |
| Every command that takes a WHO first looks whether there is one. Otherwise an item for a misspelled name would lie unnoticed. | `TestASlipIsRefusedAndNothingIsDone` for `core open`; for the other commands the regular look |
| `core hand-in` without a number never guesses: it takes no item that was passed on, and asks if several can be meant. Otherwise the wrong order ends with this report. | `TestHandInTiesTheItemToTheCommit` |
| Only the manager and the person write `agreed`. | `TestTextStaysTheSameToTheLastLetter` |
| Who may do something with an item, only the Tracker decides. A command passes on its refusal. | The regular look |
| Whoever renames a command also changes the messages of the Tracker and the merge queue, and the roles' texts. | The regular look |
| `barrier.py` works as an installed copy. A change on main does nothing until it is installed again. | The regular look |

## Why it is so
- **A waiting command asks again every second.** A call held until the end would be cut off by each new version. A thousand questions took 0.06 seconds.
- **Plain JSON over a socket, not Go's web server,** which would catch a crash inside a command and go on. Our own errors have to show at once.
- **Each command enters itself, with its lines of help.** In one common list, orders built side by side would meet.
- **The barrier decides alone.** It keeps the AI that speaks for the user from having things built outside GUI 2. If it asked `core`, it would be open whenever `core` is down.
- **The user types nothing;** an AI calls `core` for them. `outside.md` tells it when; the steps come from `core new`, and so change with the program.

## What was left out
| Left out | Time for it |
|---|---|
| A window in place of the terminal | When the user designs it |
| Giving a lost answer again; now the agent looks with `core list` | When something was done twice because of it |
| Checking who a caller is, and who may pause, change the version or write the charter | When somebody did what was not theirs |
