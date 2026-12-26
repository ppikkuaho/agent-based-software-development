# Projects

## What it is for
Projects knows which projects there are, where the folder of each one is, and how a folder becomes a project.

It hides where that is kept, where a project's repository lies, what Git has to do at the beginning, and what a folder needs for it. To everybody else a project is a name that they pass on and compare. What it promises them stands in the comments of its door, `projects.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| A project and its first item come together: an error of either leaves neither. Otherwise a project would lie there without the words that it began with, and nobody would notice. | `TestBeginIsWholeOrNotAtAll` |
| The user's work is safe: what is not committed on main is named and refused, and all that changes in the folder is one commit with the principles. | `TestNewProjectKeepsThePersonsWork` |
| The entries of the other projects stay to the letter, also fields that this version does not know. A file that cannot be understood is never written over: with half a file every project would be gone. | `TestBeginKeepsAllOtherProjects` |
| A project keeps its name, the path of its repository: the records of all parts have it. | The regular look |
| `principles.md` is a copy of docs/principles.md, because Go builds in only what lies here. | A check in project.json |

## Why it is so
- **A part of its own,** not a piece of `main.go` or of Housekeeping. There it would change for reasons that have nothing to do with each other, and whoever shows projects one day would have to repeat how one begins.
- **The caller says what the first item is.** Projects runs that in its act and knows nothing of items. So it calls nobody but Storage.
- **It refuses uncommitted work** and does not just warn: later, making folder and main the same takes an order.
- **The list is a file** as long as there is no command for a project's number of orders: somebody has to be able to change it by hand. The price: a kill between the file and the end of the act leaves a project without its first item. `core new` then says so, and how the text gets to the manager.

## What was left out
| Left out | Time for it |
|---|---|
| Noticing that a folder was moved, or that another one lies in its place | With the user's answer; drawn already |
| The list in the records, and the number of orders in the Tracker | With the command that sets the number |
| Deleting a project | When the user asks |
