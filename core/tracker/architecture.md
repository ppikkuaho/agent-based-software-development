# The Tracker

## What it is for
The Tracker knows what is open and who is next. Whatever somebody owes is an *item*: an order, a review, a finding, a question. Once its wait is over, the Tracker hands it on.

It hides how waiting works, also across a restart; who may move an item; where it goes if something fails; when an order gets a *place*, one of the few for orders under way, whose number `core builders` sets; who is reminded when. Its promises stand at `Door` in `tracker.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes.

| Fixed | Who checks it |
|---|---|
| The program may end between any two steps, and the same messages follow. Only the running clock is in memory. | `core/tracker/rule_test.go`: every test runs again with restarts |
| Record first, then read the record again after ending a wait: that can lead back to the same item within the call. | `core/tracker/rule_test.go` |
| If what an item waits for fails, it goes back only through `Met` in `internal/items`. A second way would lose why, and whom it was going to. | `TestARepairOfMainBeginsAndComesBackUntilMainIsGreen` for a failing main; otherwise the regular look |
| An item's text keeps what was said about the task, and why it came back. What is true only now, as "the agent stopped again", is a message of its own. | `TestAnAgentThatStopsIsRemindedOnce` |
| Whether an item still waits is asked of `Waits`, never worked out from `After`, which is empty while an order waits for a place. | The regular look |
| Nothing is given to a name that nobody has in the project of the item: it would lie unnoticed. | `TestNobodyIsGivenAnything` |
| Of the orders that wait only for a place, the oldest begins first. | `TestTheOldestOrderBeginsWhenAPlaceIsFree` |

## Why it is so
- **One kind of item.** Orders, reviews and findings differ only in text, so kinds with required fields were rejected. The few special rules depend on the role of whoever opened or had the item.
- **It follows news.** A second, independent design looked through everything open after each step. It is simpler, and a partial model was faster then: at worst 0.1 seconds, not 1.5, with a hundred orders. That did not justify replacing one that had passed its trials. The price: line 2 of the table.
- **What an item waits for stands at the item; `core wake` only brings a message.** When it also held off reminders, a coordinator could wait for itself unnoticed.
- **An order keeps its place** during a question, a conflict or a failed check. Otherwise eight builders failing for one reason let in eight more.
- **Whoever writes to somebody is left alone for 15 minutes from the first message.** Without the pause, a builder that asked lost its work within six seconds; without the limit, a coordinator would have had no reminder for 4 hours 38 minutes.
- **The program makes a review wait for its findings.** Before, the reviewer had to remember it.

## What was left out
| Left out | Time for it |
|---|---|
| A list of what is open; now each step reads every item ever opened | When `core open` takes 0.3 seconds in use |
| One limit on orders for all projects | When two busy projects start too many |
| Telling whoever opened an item that it is done | When somebody misses an end that mattered |
