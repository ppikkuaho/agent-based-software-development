# Projects

## What it is for
Projects knows which projects there are, where the folder of each one is, and how a folder becomes a project.

It hides where that is kept, where a project's repository lies, what Git has to do at the beginning, and what a folder needs for it. To everybody else a project is a name that they pass on and compare. What it promises them stands in the comments of its door, `projects.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| A project and its first item come in one act: an error or a kill leaves both or neither. Otherwise a project would lie there without the words that it began with, and nobody would notice. | `TestBeginIsWholeOrNotAtAll` |
| The user's work is safe: what is not committed on main is named and refused, and all that changes in the folder is one commit with the principles. | `TestNewProjectKeepsThePersonsWork` |
| projects.json has every project and its number of orders after each change, for the versions before. It is written after the act: an entry without it would come in at the next start as a project without its first item. | `TestStartBringsRecordsAndFileTogether`; the order of the two, the regular look |
| What else stands in projects.json stays, also fields that this version does not know. A file that cannot be understood is never written over: it can have a project that the records lack. | `TestBeginKeepsAllOtherProjects` |
| A project keeps its name, the path of its repository: the records of all parts have it. | The regular look |
| `principles.md` is a copy of docs/principles.md, because Go builds in only what lies here. | A check in project.json |

## Why it is so
- **A part of its own,** not a piece of `main.go` or of Housekeeping. There it would change for reasons that have nothing to do with each other, and whoever shows projects one day would have to repeat how one begins.
- **The caller says what the first item is.** Projects runs that in its act and knows nothing of items. So it calls nobody but Storage.
- **It refuses uncommitted work** and does not just warn: later, making folder and main the same takes an order.
- **The records have the list, and projects.json is a copy** for the versions before. At the start an entry that the records lack is taken in: such a version may have begun it. For a known project the number in the file does not count, and the log says so.
- **A project has moved:** change its folder in projects.json by hand. It counts from the next start.
- **The list is in memory too,** because Documents, the merge queue and the commands ask for a folder without an act.

## What was left out
| Left out | Time for it |
|---|---|
| Noticing that a folder was moved, or that another one lies in its place | With the user's answer; drawn already |
| Taking projects.json out: `file.go`; `UpdateFile` and its call in `core builders`; `free`'s look into the file; in `Start` all but reading the records; `Orders` | When no kept version reads it any more, and a moved folder has a command |
| Deleting a project | When the user asks |
