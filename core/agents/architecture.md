# Agents

## What it is for
Agents starts and resumes agents and delivers messages. One *turn*: one `core-freehand` run.

Its `Door` (`agents.go`) hides Freehand, models, makers, logins and conversation handling.

## What is fixed
Regular look: “review: one part”—`core whenever`. `Test…`: `agents_test.go`; `test_…`: `internal/turn/freehand`, with check.sh.

| Fixed | Who checks it |
|---|---|
| Go and Python share only a command line, conversation files, inbox, login alarm and Machines' setting. A turn never asks `core`. | `test_messages_and_work_survive_a_kill` |
| Files keep their names and meaning: turns survive an exchange. | One side changed: `TestMessageThatATurnMissedBeginsTheNext`, `test_messages_and_work_survive_a_kill`. Both: the regular look |
| A new generation starts without the previous conversation or last answer. Address, inbox (including receipts), folder and work stay. | `TestLastingAgentHearsANewTextOfItsRoleOnce`, `test_an_open_window_answers`, the regular look |
| Generation switches (either way): [script only](../housekeeping/architecture.md), pause all throughout, turns ended, windows closed (even detached), no person input. No lasting agent holds an item (waiting items excepted) or must retry an interrupted turn. Manager and coordinator inboxes settled. Before resuming or switching again, check each lasting agent's renewed destination `front` for its role and `every role`. | Whoever switches |
| Commands (tools: `internal/turn/freehand/in-box`) and order files go through the box, the login never. Of the user's profile they get only `FROM_LOGIN`. | `test_only_the_commands_are_in_the_box`, `test_only_a_list_of_the_login_shell_goes_into_the_box`, `TestTurnAndWindowGetTheBox` |
| With reading shut, `ssh` (not `/usr/bin/ssh`) reaches only the pool, its key held by an `ssh-agent` outside until the turn ends. | `test_commands_use_a_key_that_they_cannot_read` |
| Heard means saved in the conversation. | `test_goes_on_with_a_conversation_of_another_maker` |
| Every agent gets `every role`. | `TestOneArchitectButADesignerForEachOrder` |
| Lasting agents hear new role texts once, none during rollback. | `TestLastingAgentHearsANewTextOfItsRoleOnce` |
| While nobody answers (Claude's plan used up, login gone, service down), turns wait. Direct OpenAI limits end them. | `test_failures_are_told_apart`, `test_works_with_a_model_of_openai` |
| All roles default to Astra. Only its exact name uses the user's router; no other address gets Claude's login. Router refusals end turns except HTTP 429 naming a retry within 60 seconds. | Lasting: `TestTurnAndWindowGetTheBox`. Others: regular look. Router: `test_works_with_astra_through_the_router` |
| Builders keep their assigned effort (default high), even across summaries. | `TestTurnThatBrokeOffIsBegunAgainOnce`, the regular look |
| Window and turns share tools. Within a conversation, model, maker and effort change only with a summary. Else all is paid again. | `test_a_turn_gives_way_and_takes_over_again`, `test_goes_on_with_its_own_summary`, `TestManagerHearsOfEachEditOnce` |
| Only the user's plan pays: no key; Claude is not asked while answers would use paid credits. | `test_a_used_up_plan_costs_nothing`, `test_works_with_a_model_of_openai` |
| The ChatGPT sign-in stays outside `core`'s home, which is copied elsewhere. | `test_works_with_a_model_of_openai` |
| After another maker writes, no version before 15ac0a5 comes back: it loses the conversation. | Whoever goes back |
| What `internal/turn/freehand/claude.py` does not know of the Claude program is never an answer. | `test_unknown_behaviour_fails_and_names_the_version` |

## Why it is so
- **Files between Go and Python, Freehand unchanged.**
- **The window takes over:** a view would be deaf while `core` is down.
- **Agents write their own summaries** for the cache. Freehand caps the 400,000-token threshold at the window minus 16,384 (Astra: at most 272,000 − 16,384 = 255,616).
- **Model and generation belong in `internal/turn/roles.go`,** not role texts. `internal/turn/freehand/makers.py` knows the makers.
- For builders we request a five-minute prompt cache. Astra’s compliance and any savings are unverified.

## What was left out
| Left out | Time for it |
|---|---|
| Asking OpenAI directly | After sign-in; windows assume the Claude program |
| Renewing the five-minute cache | Once a trial holds it for an hour |
| Waiting for the plan's own time | Before a hundred orders at once |
