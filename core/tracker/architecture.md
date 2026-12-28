# The Tracker

## What it is for
The Tracker knows what is open and who is next. Whatever somebody owes is an *item*: an order, a review, a finding, a question. Once its wait is over, the Tracker hands it on.

It hides waits across restarts, who may move an item, where failures send it, reminders and when an order gets a *place*. `core builders` sets how many orders may run at once. Its promises stand at `Door` in `tracker.go`.

## What is fixed
The regular look is “review: one part”; `core whenever` gives the interval.

| Fixed | Who checks it |
|---|---|
| The program may end between any two steps, and the same messages follow. Only the running clock is in memory. | `core/tracker/rule_test.go`: every test runs again with restarts |
| Record first, then read the record again after ending a wait: that can lead back to the same item within the call. | `core/tracker/rule_test.go` |
| If what an item waits for fails, it goes back only through `Met` in `internal/items`. A second way would lose why, and whom it was going to. | `TestARepairOfMainBeginsAndComesBackUntilMainIsGreen` for a failing main; otherwise the regular look |
| An item's text keeps what was said about the task, and why it came back. What is true only now, as "the agent stopped again", is a message of its own. | `TestAnAgentThatStopsIsRemindedOnce` |
| Whether an item still waits is asked of `Waits`, never worked out from `After`, which is empty while an order waits for a place. | The regular look |
| Nothing is given to a name that nobody has in the project of the item: it would lie unnoticed. | `TestNobodyIsGivenAnything` |
| Orders waiting only for a place begin oldest first, whatever the effort. | `TestTheOldestOrderBeginsWhenAPlaceIsFree` |
| The last builder choice stays with the item and heads deliveries, independent of text and holder. | `TestAnOrderReachesMain`, `TestAnAgentThatStopsIsRemindedOnce` |

## Why it is so
- **One kind of item.** Orders, reviews and findings need no separate kinds with required fields. The roles of opener and holder decide the special rules.
- **It follows news.** A second, independent design looked through everything open after each step. It is simpler, and a partial model was faster then: at worst 0.1 seconds, not 1.5, with a hundred orders. That did not justify replacing one that had passed its trials. The price: line 2 of the table.
- **What an item waits for stands at the item; `core wake` only brings a message.** When it also held off reminders, a coordinator could wait for itself unnoticed.
- **An order keeps its place** during a question, a conflict or a failed check. Otherwise eight builders failing for one reason let in eight more.
- **Whoever writes to somebody is left alone for 15 minutes from the first message.** Without the pause, a builder that asked lost its work within six seconds; without the limit, a coordinator would have had no reminder for 4 hours 38 minutes.
- **The program makes a review wait for what was found in it.** Before, the reviewer had to remember it. When it was all that the reviewer had open, one old finding held up everything they touched (6004).

## What was left out
| Left out | Time for it |
|---|---|
| One limit on orders for all projects | When two busy projects start too many |
| Telling whoever opened an item that it is done | When somebody misses an end that mattered |
