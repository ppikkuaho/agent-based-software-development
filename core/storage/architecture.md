# Storage

## What it is for
Storage sees to it that nothing gets lost. Every part keeps its records and its files here, all below one folder, the *home*.

It hides the database, how several changes are recorded as one, how two programs are kept from sharing the records, and how the home is copied while everybody works. What it promises the other parts stands in the comments of `storage.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| The names in `storage.Of("tracker", "item")` stay as they are, and so does the way a key is written. Under a new name the old records are still there, but nobody finds them. | `core/trial.py` with the version in use. The tests of the parts stay green: they begin with an empty home. |
| What a part cannot make again never lies in the folder `cache` directly in its own folder: the copy leaves that out. What it can make again lies there, or it is copied every night. | That it is left out: `TestCopyMadeWhileActsGoOn`. What the parts put there: the regular look |
| `objectsOf` names the places of all Git repositories in the home. Machines and `main.go` choose these places; whoever moves one changes it here too. Otherwise a branch in the copy can name a commit that is not in it. | For the projects, `git fsck` before a copy is sent, every night. For the agents' folders, the regular look |
| Only `storage.go` knows the database. Two places outside change with it: the steps for putting a copy back, at the top of `housekeeping/keep.sh`, and `grown.py`, which makes a large home for trials. | The regular look |

## Why it is so
- **One table for all, each value as JSON,** not a table for each kind of record. A part gets a new record or field without a change here, and the version before can still read the rest.
- **One act at a time,** not several side by side. No part has to think about two things happening at once. An act is short, so waiting for it is not felt.
- **A database that fails ends the program,** instead of an error for every caller. Nobody could go on sensibly without records, and macOS starts the program again.
- **The copy takes the whole home but `cache` and what Git can lay out again,** not a list of what matters. A list would miss what a part adds later, and nobody would notice before the copy is needed.
- **Git lays each folder out once more, from the copy,** and only what is then the same stays out. Asked for changes, it would miss line ends. A list goes along, so that deleted files stay deleted.
- **A folder with a setting that is not in `harmless` is copied whole:** Git could start a program there. The log names the setting.
- **Other parts test with the real Storage** in a folder of their own, not with a stand-in. A stand-in would not show what a restart does.

## What was left out
| Left out | Time for it |
|---|---|
| Finding records by anything but their key; now a part reads all of a kind, also what ended long ago. A second table in here would do it, and old callers would not notice. | When `core open` takes 0.3 seconds in use |
