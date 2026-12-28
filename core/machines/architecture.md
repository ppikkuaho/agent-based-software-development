# Machines

## What it is for
Machines runs an agent's *turn* in its folder on this Mac, or a test on a *copy* of it, on any machine with room. The merge queue's copies are *checks*.

It hides which machine it is, the pool (the user's other machines), where folders lie, who gets a place first, when this Mac is full, and how a *box* keeps a command to certain places. Its promises: `machines.go`.

## What is fixed
On each machine our program `internal/holder/holder.py`, the *holder*, keeps a *place* and runs what it is given. Regular look: “review: one part” (interval in `core whenever`).

| Fixed | Who checks it |
|---|---|
| Run numbers confirm acceptance. `OnCopy` saves the folder after the act, before seeking a place. Edit once the copy is waiting, running or finished. Checks use specified commits. Retries reuse commits. | `TestCopySeesTheFolderAndLeavesItAlone` (edits while waiting), `TestHolderIsGone` (retry) |
| Checks get a place before all other copies. | `TestCheckGetsAPlaceBeforeBuilders` |
| Copies that may last over five minutes leave checks a place on each kind of machine, unless the setting has only one. After five minutes a check takes the place of such a copy, once it begins there. | `TestMachinesAreAskedAsTheSettingSays` |
| Holders outlive the program's version. So each version and the one before understand each other's holders, or turns under way never end. | `core/trial.py`, only if given the code of the version in use |
| Only words in the log of the pool's `offload` tell that a copy used up its memory. If they change, it is made anew forever. | The regular look |
| The box opens only what `internal/box/box.go` lists and the user's box.json adds; with a slip in that, only what a command needs to begin. Where reading is shut, so are the caches of core's parts and box.json's `shut`, except a command's own places. Copies here are in it. | `TestBoxOpensOnlyWhatTheUserHasAllowed`, `TestOnlyACopyOnThisMacIsInTheBox`; on the Mac, `core use` |
| Git starts what a folder's settings name. So our Git there is in the agent's box, and commits leave only by `Kept`. | `TestWhatAFolderNamesRunsInTheBox` |
| No Git of ours or a copy tidies in the background: that piles up. | `TestGitWaitsForItsTidying` |
| Agents reads the names in machines.json. | `test_commands_use_a_key_that_they_cannot_read` |
| 10 GB of disk stay free on each machine, and of this Mac what `LeaveFree` says. Tests never ask `internal/places/room_darwin.go`. | The regular look, on this Mac |

## Why it is so
- **Only long copies leave checks a place.** Otherwise it saves a change 3 seconds and costs builders 187.
- **Folders are clones.** Worktrees share main and stash.
- **What a turn leaves running in a process group of its own goes on; a copy ends whole.**
- **The holder is Python,** which all machines have. Any change asks for new places everywhere.
- **`shut` is laid once a version with it has been in use for a day.** Before going back behind that, the user's session takes it out, or the home of core can be read again. The nightly copy on srv1 still has those files.
- **The box leaves open** command lines (`pgrep`), temporary folders, and ports on this Mac, which our tests need.

## What was left out
| Left out | Time for it |
|---|---|
| Clearing old folders, 2 MB for each agent | When they take 5 GB |
| A holder for each turn; now all turns break off if theirs dies | Before a hundred orders at once |
