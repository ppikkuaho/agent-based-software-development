# Agents

## What it is for
Agents starts agents, goes on with them after a break and brings them messages. An agent works in *turns*: one run of `core-freehand`, until nothing is left to do.

It hides Freehand (which carries out what a model asks for), the Claude program and its login; each role's model; how a conversation is kept, shortened and shown in the user's window. What it promises stands at its `Door`, in `agents.go`.

## What is fixed
"The regular look" is the review of this part after 15 changes. `Test…` is in `agents_test.go`, `test_…` in `internal/turn/freehand`, run by check.sh there.

| Fixed | Who checks it |
|---|---|
| Go and Python share only a command line and the files in the conversation's folder. A turn never asks `core`, so it goes on while that is exchanged. | `test_messages_and_work_survive_a_kill` |
| Those files keep their names and meaning: turns of the version before go on beside the new one. | One side changed: `TestMessageThatATurnMissedBeginsTheNext`, `test_messages_and_work_survive_a_kill`. Both: the regular look |
| A message is marked as heard only once the conversation is saved with it. | `test_goes_on_with_a_conversation_of_another_maker` |
| Every agent is told the text `every role`, also one whose role the project has written. | `TestOneArchitectButADesignerForEachOrder` |
| If Claude does not answer (plan used up, login gone, service down), the turn waits. | `test_failures_are_told_apart` |
| Tools are the same in the window and all turns of an agent; model and effort change only with a summary. Otherwise the whole conversation is paid for again. | `test_a_turn_gives_way_and_takes_over_again`, `test_goes_on_with_its_own_summary`, for the manager's turns `TestManagerHearsOfEachEditOnce` |
| Only the user's plan pays: the Claude program gets no key, and is not asked while an answer would use paid credits. | `test_a_used_up_plan_costs_nothing` |
| What `internal/turn/freehand/claude.py` does not know of the Claude program is never an answer. | `test_unknown_behaviour_fails_and_names_the_version` |

## Why it is so
- **Files between Go and Python, and Freehand unchanged.** The old GUI 2 needed 835 lines of patches.
- **The window takes over the work from the turn.** In a second design it only showed the conversation: simpler, but no live text, no stopping the manager, and deaf while `core` was down.
- **A turn waits for Claude, however long.** The second design ended it after three tries. If the whole service failed, all orders would climb to the manager.
- **The agent writes its own summary,** not a separate call: in the trial 95 to 98 percent of each request came from the cache. Lasting roles do so from 400,000 tokens, the others when the model's window is nearly full; earlier costs more than it saves.
- **The model stands in `internal/turn/roles.go`,** not in the role's text, where an edit could change it unnoticed.
- **Builders keep their cache for five minutes, not an hour:** about a fifth cheaper, replayed on real work. If use shows less than a tenth, the hour comes back.

## What was left out
| Left out | Time for it |
|---|---|
| Models of other makers; their conversations can be read | When this reading is in use; real work once the user sees how it differs from Opus. Then no version without it can come back |
| Renewing the five-minute cache with small questions | When a trial shows that it holds for nearly an hour |
| Waiting until the plan's own time, not asking every minute | Before a hundred orders at once |
| A window that only shows the conversation | When the user designs the window |
