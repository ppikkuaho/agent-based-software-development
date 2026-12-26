# Machines

## What it is for
Machines runs commands: an agent's *turn* in its folder on this Mac, or a test on a *copy* of the folder, on any machine with room. The merge queue's copies are *checks*.

It hides which machine it is, the pool (the user's other machines), where folders lie, who gets a place first, and when this Mac is full. What it promises the other parts stands in the comments of its `Door`, in `machines.go`.

## What is fixed
On each machine our program `internal/holder/holder.py`, the *holder*, keeps a *place* and runs what it is given. "The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| A copy is the folder as it was when the run was asked for, also if it waits or is made again. | `TestCopySeesTheFolderAndLeavesItAlone`, `TestHolderIsGone` |
| Checks get a place before all other copies. | `TestCheckGetsAPlaceBeforeBuilders` |
| Runs with a limit of their own leave checks a place. If that goes away, a check takes the place of such a run after five minutes. It changes hands only when the check begins there. | `TestMachinesAreAskedAsTheSettingSays` |
| A check is known by its folder: it was given a commit, and nobody has worked there. So only the merge queue gives `Folder` a commit. | The regular look |
| Holders outlive the program's version. So each version and the one before understand each other's holders, or turns under way never end. | `core/trial.py`, only if given the code of the version in use |
| Only words in the log of `offload`, which asks the pool for places, tell that a copy used up its memory. If they change, such a check is made again for ever, and main is shut. | The regular look; the test has words of its own |
| 10 GB of disk stay free on each machine, and of this Mac what `LeaveFree` says. Tests always have room on the disk, and checks run on Linux, without `internal/places/room_darwin.go`. | The regular look, with a try on this Mac |

## Why it is so
- **No place is kept free for checks,** except from runs with a limit of their own. In a replay with two places, one kept saved a change 3 seconds, and builders waited 249, not 62.
- **Whoever starts a long test names its limit.** With a list in project.json, each trial would first need a change on main.
- **Each folder is a clone.** Git's worktrees share main and the stash.
- **What a turn leaves running in a session of its own goes on; a copy ends whole.** Agents had left 360 such jobs running on purpose.
- **The holder is Python,** which all machines have; Go would be built for each system. Any change to the file, even of a comment, asks for new places everywhere.
- **Places are asked for when somebody waits.** A second design kept them all the time: simpler, but held while nothing ran.

## What was left out
| Left out | Time for it |
|---|---|
| Clearing old folders, about 2 MB for each agent | When they take 5 GB |
| `on`, the kind of machine in project.json, for builders' tests; it counts only for checks | Before the first project that needs a Mac |
| A holder for each turn; now all turns break off if theirs dies | Before a hundred orders at once |
