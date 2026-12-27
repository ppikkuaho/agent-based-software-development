# GUI 2 as a whole

GUI 2 lets many agents build software together, for all of the user's projects, on the user's own machines. It knows who has to do what next, starts the agents, lets only tested code onto the main version, and loses nothing when it is interrupted. What to build and how is decided by the user and the agents; the program carries it out and keeps a record.

This page says how the parts fit together. What one part promises stands in its page beside its code (`tracker/architecture.md`), and what it offers in its door (`tracker/tracker.go`).

## What it has to be good at
1. **Easy to change:** a part is changed and tested alone, and no other part notices. This comes before everything else.
2. **Quick to main:** usually less than a minute from handing in.
3. **All machines work, and the user's Mac stays usable.**
4. **Whoever gets a message has something to do.**
5. **It goes on by itself** after an interruption or a new version: the same conversation, the same order.

## The nine parts
| Part | Knows, and nobody else does | So this can change without another part noticing |
|---|---|---|
| **Tracker** | What is open, who has it, and what it waits for | When a review comes due, who is reminded and when, how many orders are under way at once |
| **Agents** | Which program and model an agent is, and how its conversation goes on | Another model or maker, how a long conversation is shortened |
| **Merge queue** | How changes are joined, ordered and checked together | How many are checked at once, which checks a change needs |
| **Machines** | On which machine something runs, where a folder lies, and what an agent's command can reach on the Mac | How much of the Mac stays free, how a command is shut in |
| **Projects** | Which projects there are, where the folder and the pages of each one are, and how a folder becomes one | Where the list is kept, what a folder needs to begin |
| **Documents** | Every version of every text | How texts are kept and searched |
| **Interface** (`commands`) | Who is calling, for which project, and what the commands are called | The commands, and one day a window in place of the terminal |
| **Housekeeping** | What is paused, one project or all; the version in use; the backup | How a new version comes in, and goes back if it does not start |
| **Storage** | How records get onto the disk | The database |

**Who may call whom,** only downwards:
- Interface: all parts below it.
- Tracker: Agents, Documents.
- Agents: Machines, Documents, Housekeeping.
- Merge queue: Machines, Housekeeping.
- Everybody: Storage. The others call nobody.

A lower part says "number 44 has news" without knowing who listens. `main.go` is the only place where the parts are put together and where such news is passed on. Through it the Tracker also asks how anything with a number stands, and of a change which files it touched and whether main is red; three parts get the folder of a project, and Machines also the names and pages of all; and Projects gets the number of orders from the Tracker, for the versions before that read it in a file.

## Three ideas that carry the rest
**Whatever takes time has a number:** an item, a run on a machine, a change that was handed in. It is open, good or bad, and says why. An item can wait for any number. So a new thing to wait for needs nothing new in the Tracker.

**An item is with exactly one:** an agent, the user, or what it waits for. If that turns out bad, the item goes back to whoever let it wait, with the reason. This one rule carries a conflict, a red check, a failed test and an order that was dropped.

**One program runs, and it alone writes the records.** Agents, tests and builds are programs of their own. They go on while it is exchanged, and it finds them again by their numbers.

## One order, from the plan to main
1. The planner opens an order for a builder, to begin after 41 and 42. It gets number 43. *(Interface, Tracker, Documents)*
2. When 41 and 42 are good, a new builder gets it, in a folder of its own. *(Tracker, Agents, Machines)*
3. Its tests run on another machine, on a copy of the folder. *(Machines)*
4. It hands in its change, number 44. Item 43 now waits for 44, and then it is done. *(Merge queue, Tracker)*
5. 44 is joined with the newest main and checked. Even on green, 43 waits until the queue reports 44 on main. Conflict or red: the same builder has 43 again, with the reason, in the same conversation. If main itself is red, 44 waits, and the test architect gets an item.

A review goes the same way: it is an item that waits for the change. A finding is an item that the review waits for.

## What is fixed, and who checks it
| Rule | Checked by |
|---|---|
| A part uses another only through its door and only as listed above. Each keeps its own records and files; no other reads them. The sole exception is below. | Go keeps `internal` private. `TestPartsKnowOnlyWhomTheyMay` checks Go imports and part names in Go calls to Storage, not arbitrary paths or Python. The regular look checks those and what `main.go` hands on. |
| **Only for commands with reading shut** (5904; the box stays off), Agents takes SSH host names from the keys in Machines' machines.json, skipping `here`. Without the file Agents gets none; Machines uses `srv1` and `here`. | `test_commands_use_a_key_that_they_cannot_read` checks configured names, not whether defaults agree. |
| Machines owns the pool. Changes to its format or defaults can affect both parts. The restrictive box names agents/ssh so commands can read it; Machines does not read Agents' records. | The regular look checks these paths against the Agents and Machines pages. A breach is a finding to close before the next version. |
| What the parts record together, for a command or for news, is one *act*: it is recorded whole or not at all, and there is one act at a time | `TestActThatFailsLeavesNothing` |
| Nothing slow inside an act: Git, machines and programs stay outside because everyone else waits. The only Git exception: in the first act, before serving anyone, Projects checks the history of each inherited unmarked folder once to see whether to mark it. | The regular look; `TestFirstStartMarksOnlyWhatCanBeTheProject` checks which folders get marked. |
| What each piece of news settles is recorded in the same act as the news. Machines records the end of the check and notifies the queue in one act. The queue wakes after that act. | The regular look |
| A pause or restart can come between green and the move of main. The queue moves main with Git outside any act. Only once main has 44 does the queue record 44 as good and notify Tracker in a new act. In that same act Tracker clears the wait for 44 and ends 43 if nothing else is owed. | The regular look; `TestInAPauseAProjectTakesNoStepAndAnotherDoes` and the restart checks below |
| Starting and going on are the same code. A part looks in its records for what is open and takes the next step, so a step has to bear being begun twice | `TestEndArrivesOnceAcrossARestart`, `TestEndAfterTheMoveGetsInOnce`; `core/trial.py` ends the program in the middle |
| The version before can read what a new one records: a field keeps its type and meaning and is not taken out, what is new gets a new field. Otherwise there is no way back | `core/bring-in.sh` tries it with the version in use, before a new one replaces it |
| A kind of record keeps its name, and the key by which a record is found stays as it is. Otherwise what was recorded is still there, and nobody finds it | `core/bring-in.sh`, for the items and their texts; otherwise the regular look |
| Only the merge queue moves main | `TestFolderFollowsMainAndNeverMovesIt` |
| Agents talk to Claude only on the user's Mac. What runs on other machines gets no login, and none lies in the program's own folder, the *home*, which is copied to another machine each night | the regular look |

The regular look: a new reviewer checks a part against its page and the whole against this one; `core whenever` shows the current change counts under “review: one part” and “review: the whole”.

For the owner: Use `core read N` with the change number to see how the change stands, the files touched if listed, and, once good, the commit on main. A good change shows the overall verdict, not the individual checks, their run numbers or their output. Use the item, review or finding number for its outcome.

## Why it is like this
| Decided | Compared with | Because |
|---|---|---|
| An item waits for numbers | The Tracker knows the merge queue and the machines, and waits for each in its own way | Each new thing to wait for would change the Tracker |
| Agents decide, the program carries out | Rules in the program for each kind of ticket, review and finding | Whoever sees the case judges it better than a rule made beforehand, and each new case would ask for another rule. The few rules that the Tracker has all the same, for reviews, places and a red main, stand on its page |
| An agent's folder is a name, and only Machines knows where it is | A path on this Mac, known to three parts | Large projects, or models that have to work closed in, may need folders elsewhere one day |
| A part tells who asked for its news | One list of everything that happens, which all read | Every part would come to hang on that list |
| One reminder, then somebody else has the item | A case of its own for each way in which an agent can stop | It also carries a crash and a service that does not answer |

The parts were drawn twice, by two agents who did not know of each other, and compared on the same cases.

## Left out, and when it would be time
- **Conversations on other machines:** when the memory of the Mac is full; by our figures at about 90 agents at once, with half of it kept free.
- **Models that work closed in:** when one is approved. Machines then gives a closed folder, and Agents runs each command there.
- **Choosing a machine, stopping an agent:** nobody has needed them so far.
