# The merge queue

## What it is for
The merge queue brings changes to main, and only tested ones. All that are in line are joined on top of the newest main and checked together: a *round*.

It hides how changes are joined; who is next; which checks a change needs; whom a red check counts against; how the user's own folder follows main. Its promises stand at its `Door`.

## What is fixed
| Fixed | Who checks it |
|---|---|
| Main moves only if it is still the commit that the round was joined with. | `TestMainMovedByAnotherDuringTheCheck` |
| If the program ends between the move of main and its record, `Move` or `Has` notices. The test fails only if both are gone. | `TestEndAfterTheMoveGetsInOnce` |
| Only a conflict with main itself sends a change back, not one with an earlier change of the round, not on main yet. | `TestChangesInLineGetInTogether` |
| After a red round each is tried alone, and nobody is told. Once the fault is found, the rest go together again. Otherwise a repair of main waits behind them all. | `TestRedRoundCountsAgainstTheOneAtFault` |
| A red check counts against a change only once main alone has passed. | `TestRedCountsAgainstWhoeverCausedIt` |
| A round is checked by its own project.json, which lists the checks. If that file changes, all run. | `TestChangeGetsTheChecksItsFilesNeed` |
| Main alone is checked by main's project.json. Otherwise a change whose check main cannot pass waits for ever. | `TestRedCountsAgainstWhoeverCausedIt` |
| The checks needed are one command, and the first red one ends it. A later green one would hide it. | `core/trial.py` |
| What the loop writes over, it reads anew in the same act: a change can be taken back meanwhile. One no longer open stays as it is, a round that lost one is not written. Only "good" is: main has it. | `TestTakenBackStaysOffMain` |
| No change gets in with a dropped commit below it. Otherwise the builder's next one brings it. | `TestTakenBackStaysOffMain` |
| Git starts what a folder's settings name. So `Take` reads it only in the box. | `TestTakeRunsWhatAFolderNamesInTheBox` |
| Our Git never tidies in the background. | `TestQueueGitWaitsForItsTidying` |
| The name of a commit not on main never goes, thanks to `--merged`. | `TestTakenCommitIsKeptUntilMainHasIt` |
| In a pause no check begins, main stands still. The loop looks anew before each step. | `TestInAPauseAProjectTakesNoStepAndAnotherDoes` |
| No file in the user's folder is overwritten that the user has changed or Git ignores. | `TestFolderFollowsMainAndKeepsThePersonsWork` |

## Why it is so
- **One check for all in line.** One for each is quicker, but brings versions to main that nobody tested whole.
- **Main is checked anew after each red.** Remembering its result saves a check, but refuses sound ones if a machine goes bad.
- **After a red round one by one, not by halves.** For two or three it costs the same.
- **If main is red, the change waits** until main moves, or ten minutes. These also serve a test that failed by chance.

## What was left out
| Left out | Time for it |
|---|---|
| Running the checks of one change separately; 25 seconds less for one in nine | When a project needs both Linux and a Mac for them |
| Documents going past a round under way | When somebody must wait for one |
| Noticing that a check reads files not listed for it (`uses`) | When main turns red from it |
