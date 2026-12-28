# Storage

## What it is for
Storage keeps every part's records and files under one folder, the *home*. It hides the database, how changes are recorded together, how it keeps a second program away and copies the home during work. See `storage.go`.

## What is fixed
The regular look is “review: one part”; `core whenever` gives the interval; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| `Replace` syncs the whole text before replacing a file in one step, with the rights of a new file. On error the old file stays. | `TestReplace`; sync before rename: the regular look |
| Keep the names in `storage.Of("tracker", "item")` and the spelling of keys or nobody finds the old records. | `core/trial.py` with the version in use. The tests of the parts stay green: they begin with an empty home. |
| What a part cannot make again never lies in the folder `cache` directly in its own folder: the copy leaves that out. What it can make again lies there, or it is copied every night. | That it is left out: `TestCopyMadeWhileActsGoOn`. What the parts put there: the regular look |
| `objectsOf` names the places of all Git repositories in the home. Machines and `main.go` choose these places; whoever moves one changes it here too. Otherwise a branch in the copy can name a commit that is not in it. | For the projects, `git fsck` before a copy is sent, every night. For the agents' folders, the regular look |
| Only `storage.go` knows the database. Two places outside change with it: the steps at the top of `housekeeping/keep.sh`, which put a copy back, and `grown.py`. | The regular look |

## Why it is so
- **One table for all, each value as JSON,** not a table for each kind of record. A new record or field needs no change here, and the version before can read the rest.
- **One act at a time,** not several side by side. No part has to think about two things at once, and an act is short.
- **`Where` keeps in memory which records fulfil a part's condition,** never their values, so what ended long ago costs nothing. That cannot go wrong: only Storage writes, one act at a time, and the lock keeps a second program away. An act that is not recorded takes the lists with it; the next question makes new ones.
- **A database that fails ends the program.** Nobody could go on without records, and macOS starts it again.
- **The copy takes the whole home but `cache` and what Git can lay out again,** not a list of what matters. A list would miss what a part adds later, unnoticed until the copy is needed.
- **Git lays each folder out once more, from the copy,** and only what is then the same stays out. Asked for changes, it would miss line ends. A list keeps deleted files deleted.
- **A folder with a setting that is not in `harmless` is copied whole:** Git could start a program there. The log names the setting.
- **Other parts test with the real Storage** in a folder of their own: a stand-in shows no restart.

## What was left out
| Left out | Time for it |
|---|---|
| Finding records by a word that the caller chooses; now a part reads all of a kind for that. A second table would do it. | When `core open` takes 0.3 seconds in use |
