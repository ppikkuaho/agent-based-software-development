# Projects

## What it is for
Projects knows which projects there are, where the folder of each one is, and how a folder becomes a project.

It hides where that is kept and how a folder is known again. To everybody else a project is a name. Its promises stand in the comments of its door, `projects.go`.

**No trial with a real folder in its list,** until marks are in use: the trial would mark it as its own, and the real project would have no folder. Put clones there before its first start.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| The recorded place and the mark in the folder's Git, the path of the repository, are the project only together, whichever way leads there, also through a link. Otherwise GUI 2 writes into the wrong folder unnoticed. | `TestPlaceAndMarkTogetherAreTheProject`, `core/trial.py` |
| The first start marks only a folder with the project's history, never writes over a mark, and decides once for each project. | `TestFirstStartMarksOnlyWhatCanBeTheProject` |
| A project and its first item come in one act: an error or a kill leaves both or neither. | `TestBeginIsWholeOrNotAtAll` |
| What is not committed on main is named and refused, and all that changes in the user's folder is one commit with the principles. | `TestNewProjectKeepsThePersonsWork` |
| projects.json has every project, its folder and its number of orders after each change, for the versions before. It is written after the act, or the next start would take in a project without its first item. | `TestStartBringsRecordsAndFileTogether`; the order of the two, the regular look |
| What else stands in projects.json stays. A file that cannot be understood is never written over: it can have a project that the records lack. | `TestBeginKeepsAllOtherProjects` |
| A project keeps its name, the path of its repository: the records of all parts have it. | The regular look |
| `principles.md` is a copy of docs/principles.md, because Go builds in only what lies here. | A check in project.json |

## Why it is so
- **A part of its own,** not of `main.go` or Housekeeping. There it would change for unrelated reasons.
- **The caller says what the first item is.** Projects runs that in its act and knows nothing of items. So it calls nobody but Storage.
- **It refuses uncommitted work**: later, making folder and main the same takes an order.
- **The records have the list, and projects.json is a copy** for the versions before. At the start only entries the records lack are taken in.
- **A shared history only makes `core new` ask:** all projects from one template have it. Only what is checked out counts, as versions before have fetched main into whatever lay there.
- **"No folder now" is an error,** because otherwise an old charter would count as the newest once the folder is back.
- **The list is in memory too,** because others ask for a folder without an act.

## What was left out
| Left out | Time for it |
|---|---|
| Noticing by itself that a folder has moved | When one stayed behind unnoticed |
| Taking projects.json out: `file.go`; `UpdateFile` and its call in `core builders`; `free`'s look into the file; in `Start` all but reading the records; `Orders` | When no kept version reads it |
| Deleting a project | When the user asks |
