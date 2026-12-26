# The merge queue

## What it is for
The merge queue brings changes to main, and only tested ones. All that are in line are joined on top of the newest main and checked together: a *round*.

It hides how changes are joined; who is next; which checks a change needs; whom a red check counts against; how the user's own folder follows main. What it promises the other parts stands in the comments of its `Door`, in `mergequeue.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test does it.

| Fixed | Who checks it |
|---|---|
| Main moves only if it is still the commit that the round was joined with. | `TestMainMovedByAnotherDuringTheCheck` |
| If the program ends after main has moved and before that is recorded, `Move` or `Has` notices that the work is in. The test fails only if both are gone. | `TestEndAfterTheMoveGetsInOnce` |
| Only a conflict with main itself sends a change back, not one with an earlier change of the round, which is not on main yet. | `TestChangesInLineGetInTogether` |
| After a red round each is tried alone, and nobody is told. Once the fault is found, in a change or in main, the rest go together again. Otherwise a repair of main waits behind them all. | `TestRedRoundCountsAgainstTheOneAtFault` |
| A red check counts against a change only once main alone has passed. | `TestRedCountsAgainstWhoeverCausedIt` |
| A round is checked by its own project.json, which lists the checks. If that file changes, all run. | `TestChangeGetsTheChecksItsFilesNeed` |
| Main alone is checked by main's project.json. Otherwise a change with a check that main cannot pass waits for ever. | `TestRedCountsAgainstWhoeverCausedIt` |
| The checks needed are one command, and the first red one ends it. A later green one would hide it. | `core/trial.py` |
| In a pause the queue takes no step for the project: no check begins, main stands still, and results wait in Machines. | `TestInAPauseAProjectTakesNoStepAndAnotherDoes` |
| In the user's folder no file is overwritten that the user has changed, or that Git ignores. | `TestFolderFollowsMainAndKeepsThePersonsWork` |

## Why it is so
- **One check for all in line.** A second, independent design began one for each change at once. Quicker with several in line, but versions get to main that were never tested as a whole.
- **Main is checked anew after each red.** Remembering its result for five minutes saves a check, but refuses a sound change if a machine goes bad meanwhile.
- **After a red round one by one, not by halves.** For two or three changes it costs the same.
- **If main is red, the change waits** until main moves, or ten minutes. These also serve a test that failed by chance.

## What was left out
| Left out | Time for it |
|---|---|
| Running the checks of one change separately; about 25 seconds less for one change in nine | When a project needs both Linux and a Mac for them |
| Documents going past a round under way | When somebody has to wait for one; reckoned at seven times a day, a minute each |
| Noticing that a check reads files not listed for it (`uses`) | When main turns red because of it |
| Telling somebody that the user's folder stays behind | When the user has worked with old files unnoticed |
