# Merging: architecture

Part of the [technical architecture](../../docs/architecture.md). Its index names the file of each letter, and the calls named here are logical ones.

## L. Submission, landing and correction

Main has one way in: `dev submit`, for a ticket, and `gui2 submit WORKSPACE REVISION`, for a commit without one. Both put a row into the table `merges`, start `gui2 merge WORKSPACE` and wait for the outcome. The project needs no file for it but `pipeline.json`, and not even that if it has a `go.mod`.

`gui2 merge` is one short process per project. It holds `merging.lock`, takes the commits in line one after the other, oldest first, and ends when none is left that it has not looked at, or hands over to another build between two of them (R):

| Step | If it is stopped here |
|---|---|
| 1. Is the commit in main already? Then record it, step 6 | |
| 2. Join it with main, in the repository of main. A conflict refuses it with the file names | Nothing has happened |
| 3. Ask Work, and note the joined commit in the row. From here until the try ends, the ticket cannot be withdrawn or reassigned | It is not in main, so it starts again |
| 4. Run the checks of the joined commit | Starts again; what has passed counts |
| 5. Ask Work again, then move main, only from where it was read | Step 1 finds it in main |
| 6. Record the submission, the landing and the completed ticket in one transaction | Step 1 finds it in main |

- *Refused* is a conflict, a failed check that main passes, a wrong `pipeline.json`, or a ticket that was taken away. The attempt stays open, and the implementer submits again. Nobody else has to act.
- *Waiting* is a pause, a hold or return of the design, a main that does not pass the check either, or a merge that could not be done for a reason outside the change. A pause does not hold back a commit without a ticket. The watcher's regular look has everything in line looked at again, and so does each merge. An implementer whose change is in line is not reminded, and keeps its place.
- *The same commit again* goes on with its row, or is a new try after a refusal. Another commit takes the place of one that waits, but not of one that is being merged.
- *Main does not pass.* The test engineer, or the coordinator as long as there is none, is told once for each commit on main and each check that it fails, with the place of the output.
- *Main is guarded.* `gui2 merge` puts a hook into the repository that refuses every push to main. It removes lock files that a killed `git update-ref` left, because only it moves main.

`pipeline.json` names the checks under `fast`: a name with `run`, a shell command, and if needed `uses`, the files it gets, and `inputs`, files beside the archive of Go modules, found in `$OFFLOAD_INPUTS`; `on`, `mac` or `linux`, if it can run only there. Without `uses` it gets all files. Without the file, a project with a `go.mod` gets `go vet` and `go test`; any other is refused and told what to write. All checks run side by side, each in a kept folder with nothing but the files it names and an empty home. The files, the command and the inputs together name a pass, and what has passed is not run again. The tools of the Mac, such as Go itself, are not part of that name. If one fails, main's own check of that name runs once on main alone, to tell a fault of the change from one of main.

*The time limit* is three times `budget` in `pipeline.json`, in seconds, 60 unless it says otherwise. At a worker it begins when the files have arrived; while they travel, only a lost connection ends the check. It is no verdict. A check that does not end in time is made once more, in another place if there is one, and refuses the change only the second time. It never leads to a check of main, and main counts as sound if its own check does not end in time.

**The places.** A check runs on a worker in the pool or on this Mac, whichever takes it first. `internal/merging/worker.go` chooses; `worker.sh` is the one script for all places. It gets the folder and the tools as arguments and starts the command from an empty environment.

- *Who takes it.* Each entry of `Workers` in `settings.json` is asked in turn, then this Mac. A worker that is busy for two seconds, does not live or cannot be reached is passed over. Whatever ends without the status of a check, a lost connection or a worker that was taken away, says nothing about the change, and the next place starts it anew. A check that runs only on Linux waits for a worker as long as its limit; then the change stays in line.
- *Ready.* A machine takes a check only when one with the same Go, modules and inputs has ended there, passed or failed. An empty file `ready.DIGEST` in the kept folder says so, also after the worker moved away and came back. No merge brings a new machine its files: when the line is empty and everybody has an answer, `gui2 merge` lets go of its lock and makes these first runs, the fast checks of main, at each worker that lacks one. They have the lock `first.lock` and the folder `merging/first` for themselves, so the next change is merged meanwhile, on this Mac. One that is cut off, or does not end in time, is made again after a later merge. Only a check with `"on": "linux"` also goes to a machine that is not ready, if no ready one takes it.
- *The worker* is one background job of the pool with four cores that can be taken away at any time. It does one check after the other in its scratch folder, touches the file `alive` there and ends after 30 minutes without a check. Compiled code, Go and the inputs lie in the folder that the pool keeps for a project on each machine. The pool clears it away 72 hours after its last use, or an hour after it when the disk is nearly full.
- *Asking* is one SSH connection. The worker says which inputs it does not have; the files, these inputs, the command and the script go there, and the output and the status come back. Nothing else leaves this Mac.
- *The output* of a check that ran to an outcome ends with the place: `Ran on srv1.`, with the name of the machine, or `Ran on this Mac.`
- *Keeping workers.* `Workers` lists places by the names of the pool, for example `["any", "any"]`; without it this Mac does everything. The regular look starts `offload` for each entry whose client does not run. The client keeps the lock `merging/worker-N.log.lock` until its job ends, and the pool's start lines in `worker-N.log` say where the job is, also after it was moved. A client that lost its connection is replaced; the job it left ends by itself. No worker starts while the Go for Linux is of another version than the installed one.
- *What a killed merge left.* Each check on this Mac has the locked file `running` of its folder open, and so has what it starts. The next check there first ends the process groups of whatever still has it. If the lock is not free after five seconds, the change stays in line. A program that Python started in a session of its own is not found.
- *`dev run -- COMMAND`* takes the files of the worktree as they are, without what Git ignores, through the same places and prints what came out. It is no evidence for a merge, so it also works during a pause and while the design is held, but not for a ticket that was taken away.

What others read keeps its form: a merge leaves the rows in the attempt, `landings` and `completions` that it always left, with the folder of the checks' output as evidence. A refused or waiting try is only in `merges`.

**Long tests** stand under `long` in `pipeline.json`: a name with `run` and `every`, which is `"merge"` or a time like `"24h"`. `build` beside them is the command that makes the build. A project without `long` has none of what follows. When a test is due, the watcher starts `gui2 long WORKSPACE`, at most one per project. It takes the newest main, builds once, and runs every due test on it, one after the other and at low priority. A test gets a fresh checkout, the folder of the build in `$GUI2_BUILD`, `$OFFLOAD_INPUTS` and the real home. Merges do not wait for it.

- *Due* is a test if main is newer than the version of its last run, and it failed there, or `every` has passed since that run began. A test without a run is due.
- *Each run* leaves a row in `trials` at its end: pass, fail, or unknown for the exit status 75, which wakes nobody. Two hours are the limit; what takes longer has failed. After a kill or a pause there is no row, so the test is still due. The next round first ends what a killed one left running.
- *The build* is the first test, with the name `build`. If it does not pass, the others do not run before the next merge. A new build that passes removes the older ones, except one that a running command names.
- *Into use.* `use` beside `build` is the command that puts `$GUI2_BUILD` into use, and `"use": true` marks a long test that a version has to pass for it. The marked ones run first. After each test `gui2 long` asks the rows of `trials` whether the version is good (`Good` in Work): every marked test has passed on it, and the last judgment of no other long test is a failure. Then the command runs once, like a test, with a row named `use`. After a kill or a pause it is still due, until a newer version is built. Without `use` nothing comes into use. What the command does is the project's own; nothing here knows of links, folders or a keeper.
- *What a long test judges* is the version, wherever it runs. At least one marked test has to run on the machine where the version will be used, with the folder made there. It runs at most once in each round.
- *A failure* is told once, with the merges since the last pass. The watcher finds the failed rows that no message is about, so neither a pause nor a kill loses one. The test engineer gets it, or the coordinator as long as there is none.
- *A round that cannot run*, for example because the disk is full, is told to the same agent, once for each version and reason. It is tried again every minute.
- *The watcher stays* while main has a version that a long test has not judged, or a good one is not in use yet.

**The time budget.** When the middle of the last ten merges, from submission to main, goes above `budget`, the test engineer, or else the coordinator, is told once, and again only after it was not above in between; this is worked out from `merges` and the messages at each look, and nothing is stored for it.

**Records of the merge queue.** Earlier builds merged through a separate landing tool. Their attempts, landings, causes and investigations stay as they are and are read where a merge of today would be: in reviews, fixes, stages and history. A ticket whose submission was still in the queue cannot be taken from its implementer, because it could still get to main there. One that the queue refused, and that nobody returned, can only be reassigned or withdrawn. So before a project changes from such a build to this one, or back, no agent has a turn, the queue is empty, and no ticket is submitted and not yet on main: neither way sees what waits in the other. `QueueState` in `settings.json` is read by no part of this build.
