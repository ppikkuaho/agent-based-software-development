# Agents

## What it is for
Agents starts agents, goes on with them after a break and brings them messages. An agent works in *turns*: one run of `core-freehand`, until nothing is left to do.

It hides Freehand (which carries out what a model asks for); each role's model, its maker and the login there; how a conversation is kept, shortened and shown in the user's window. What it promises stands at its `Door`, in `agents.go`.

## What is fixed
"The regular look" is the review of this part after 15 changes. `Test…` is in `agents_test.go`, `test_…` in `internal/turn/freehand`, with check.sh.

| Fixed | Who checks it |
|---|---|
| Go and Python share only a command line and the files in the conversation's folder. A turn never asks `core`, so it survives an exchange of `core`. | `test_messages_and_work_survive_a_kill` |
| Those files keep their names and meaning: turns of the version before go on beside the new one. | One side changed: `TestMessageThatATurnMissedBeginsTheNext`, `test_messages_and_work_survive_a_kill`. Both: the regular look |
| A message is heard only once the conversation is saved with it. | `test_goes_on_with_a_conversation_of_another_maker` |
| Every agent is told the text `every role`, also in a role that the project wrote. | `TestOneArchitectButADesignerForEachOrder` |
| If the maker does not answer (plan used up, login gone, service down), the turn waits. | `test_failures_are_told_apart`, `test_works_with_a_model_of_openai` |
| Tools are the same in an agent's window and all its turns; model, maker and effort change only with a summary. Otherwise all is paid again. | `test_a_turn_gives_way_and_takes_over_again`, `test_goes_on_with_its_own_summary`, for the manager `TestManagerHearsOfEachEditOnce` |
| Only the user's plan pays: no maker gets a key, and Claude is not asked while an answer would use paid credits. | `test_a_used_up_plan_costs_nothing`, `test_works_with_a_model_of_openai` |
| The ChatGPT sign-in lies outside the home of `core`: that is copied to another machine. | `test_works_with_a_model_of_openai` |
| Once another maker's model has written, no version before 15ac0a5 comes back: it loses the conversation. | Whoever goes back |
| What `internal/turn/freehand/claude.py` does not know of the Claude program is never an answer. | `test_unknown_behaviour_fails_and_names_the_version` |

## Why it is so
- **Files between Go and Python, and Freehand unchanged.** The old GUI 2 needed 835 lines of patches.
- **The window takes over the work from the turn.** Only showing the conversation has no live text and is deaf while `core` is down.
- **A turn waits, however long.** Otherwise a failing service brings all orders to the manager.
- **The agent writes its own summary,** not a separate call: 95 to 98 percent then come from the cache. Lasting roles do so from 400,000 tokens, the others when the model's window is nearly full; earlier costs more than it saves.
- **The model stands in `internal/turn/roles.go`,** not in the role's text, where an edit could change it unnoticed. Its name says the maker; only `internal/turn/freehand/makers.py` knows what differs.
- **Builders keep their cache for five minutes, not an hour:** a fifth cheaper on real work. If use shows less than a tenth, the hour comes back.

## What was left out
| Left out | Time for it |
|---|---|
| A role with a model of OpenAI | After a sign-in; with a window once `internal/turn/freehand/talk.py` asks `internal/turn/freehand/makers.py` |
| Renewing the five-minute cache with small questions | When a trial shows that it holds for nearly an hour |
| Waiting until the plan's own time, not asking every minute | Before a hundred orders at once |
| A window that only shows the conversation | When the user designs the window |
