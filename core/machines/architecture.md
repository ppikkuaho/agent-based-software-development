# Machines

## What it is for
Machines runs an agent's *turn* in its folder on this Mac, or a test on a *copy* of it, on any machine with room. The merge queue's copies are *checks*.

It hides which machine it is, the pool (the user's other machines), where folders lie, who gets a place first, when this Mac is full, and how a *box* keeps a command to certain places. Its promises stand at its `Door`, in `machines.go`.

## What is fixed
On each machine our program `internal/holder/holder.py`, the *holder*, keeps a *place* and runs what it is given. "The regular look" is the review after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| A copy is the folder as it was when the run was asked for, also if it waits or is made again. | `TestCopySeesTheFolderAndLeavesItAlone`, `TestHolderIsGone` |
| Checks get a place before all other copies. Among equals, the project with the fewest under way is next. | `TestCheckGetsAPlaceBeforeBuilders` |
| Copies that may last over five minutes, by the command or project.json, leave checks a place on each kind of machine, unless the setting has only one. After five minutes a check takes the place of such a copy. It changes hands only when the check begins there. | `TestMachinesAreAskedAsTheSettingSays` |
| Holders outlive the program's version. So each version and the one before understand each other's holders, or turns under way never end. | `core/trial.py`, only if given the code of the version in use |
| Only words in the log of `offload`, which asks the pool for places, tell that a copy used up its memory. If they change, it is made anew for ever. | The regular look; the test has words of its own |
| The box opens only what `internal/box/box.go` lists and the user's box.json adds, nothing if that has a slip. Copies here are in it. | `TestBoxOpensOnlyWhatTheUserHasAllowed`, `TestOnlyACopyOnThisMacIsInTheBox`; on the Mac, `core use` |
| The names in `machines.json`, with `here` for this Mac, are also read by Agents' `turn.py`, for the key of the pool. | `test_commands_use_a_key_that_they_cannot_read` in Agents |
| 10 GB of disk stay free on each machine, and of this Mac what `LeaveFree` says. Tests never ask `internal/places/room_darwin.go`. | The regular look, with a try on this Mac |

## Why it is so
- **No place is kept free for checks,** except from copies that may last over five minutes. It would save a change 3 seconds and cost builders 187.
- **Whoever starts a long test names its limit.**
- **Each folder is a clone.** Git's worktrees share main and the stash.
- **What a turn leaves running in a process group of its own goes on; a copy ends whole.** Agents had left 360 such jobs running on purpose.
- **The holder is Python,** which all machines have; Go would be built for each system. Any change asks for new places everywhere.
- **The box leaves open** command lines (`pgrep`), temporary folders, and ports on this Mac, which our tests need.

## What was left out
| Left out | Time for it |
|---|---|
| The holder reads a copy's .profile outside the box, and a test can write it | The next change to the holder |
| Clearing old folders, about 2 MB for each agent | When they take 5 GB |
| `on`, the kind of machine in project.json, for builders' tests; it counts only for checks | Before the first project that needs a Mac |
| A holder for each turn; now all turns break off if theirs dies | Before a hundred orders at once |
