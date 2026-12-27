# Agents

## What it is for
Agents starts agents, continues them after a break and brings them messages. An agent works in *turns*: one run of `core-freehand`, until nothing is left.

It hides Freehand (which runs a model's calls); each role's model, its maker and the login there; how a conversation is kept, shortened and shown to the user. Its promises stand at `Door` in `agents.go`.

## What is fixed
"The regular look" is the review of this part after 15 changes. `Test…` is in `agents_test.go`, `test_…` in `internal/turn/freehand`, with check.sh.

| Fixed | Who checks it |
|---|---|
| Go and Python share only a command line, the files in the conversation's folder and Machines' setting. A turn never asks `core`, and survives its exchange. | `test_messages_and_work_survive_a_kill` |
| Those files keep their names and meaning: turns of the old version go on beside the new. | One side changed: `TestMessageThatATurnMissedBeginsTheNext`, `test_messages_and_work_survive_a_kill`. Both: the regular look |
| Commands (their tools: `internal/turn/freehand/in-box`) and the files of an order go through the box, the login never. Of the user's profile they get only `FROM_LOGIN`. | `test_only_the_commands_are_in_the_box`, `test_only_a_list_of_the_login_shell_goes_into_the_box`, `TestTurnAndWindowGetTheBox` |
| With reading shut, `ssh` (not `/usr/bin/ssh`) reaches only the pool, its key held by an `ssh-agent` outside until the turn ends. | `test_commands_use_a_key_that_they_cannot_read` |
| A message is heard only once the conversation is saved with it. | `test_goes_on_with_a_conversation_of_another_maker` |
| Every agent is told the text `every role`. | `TestOneArchitectButADesignerForEachOrder` |
| A lasting agent hears a new text of its role once, but none from during a way back. | `TestLastingAgentHearsANewTextOfItsRoleOnce` |
| While no maker answers (Claude's plan used up, login gone, service down), the turn waits, however long. Else the manager gets every order. OpenAI's limit ends it. | `test_failures_are_told_apart`, `test_works_with_a_model_of_openai` |
| Agents of one order have Astra. Only its exact name goes through the user's router; no other address gets Claude's login. A refusal there ends the turn, unless it names at most 60 seconds. | `test_works_with_astra_through_the_router` |
| Tools are the same in window and turns; model, maker and effort change only with a summary. Else all is paid again. | `test_a_turn_gives_way_and_takes_over_again`, `test_goes_on_with_its_own_summary`, for the manager `TestManagerHearsOfEachEditOnce` |
| Only the user's plan pays: no maker gets a key; Claude is not asked while an answer would use paid credits. | `test_a_used_up_plan_costs_nothing`, `test_works_with_a_model_of_openai` |
| The ChatGPT sign-in lies outside `core`'s home, which is copied elsewhere. | `test_works_with_a_model_of_openai` |
| Once another maker's model has written, no version before 15ac0a5 comes back: it loses the conversation. | Whoever goes back |
| What `internal/turn/freehand/claude.py` does not know of the Claude program is never an answer. | `test_unknown_behaviour_fails_and_names_the_version` |

## Why it is so
- **Files between Go and Python, and Freehand unchanged.**
- **The window takes over the work.** A view would be deaf while `core` is down.
- **The agent writes its own summary:** 95 percent come from the cache. Lasting roles do so from 400,000 tokens; earlier costs more.
- **The model stands in `internal/turn/roles.go`,** not in the role's text. Only `internal/turn/freehand/makers.py` knows how makers differ.
- **Builders keep their cache for five minutes, not an hour:** a fifth cheaper. Below a tenth in use, the hour comes back.

## What was left out
| Left out | Time for it |
|---|---|
| A role asking OpenAI directly | After a sign-in; a window needs more, see `internal/turn/roles.go` |
| Renewing the five-minute cache | Once a trial holds it for an hour |
| Waiting for the plan's own time | Before a hundred orders at once |
