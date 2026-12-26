# Housekeeping

## What it is for
Housekeeping has the pause, the version in use, the backup, and the word to the user when no agent can bring it.

It hides how a version is tried and turned back, how macOS keeps the program running, when and where copies are made, and how a word reaches the user. `keep.sh`, the script that starts the program (`core`) again and again, belongs to it. What it promises the other parts stands in the comments of its `Door`, in `housekeeping.go`.

## What is fixed
"The regular look" is the review of this part after every 15 changes; no test checks those lines.

| Fixed | Who checks it |
|---|---|
| The file `next` is written last, after build and records are copied: from then on `keep.sh` starts the new version. | `TestUse` |
| `failed` counts only if it names the `Folder` of this exchange. Nothing clears it, and the same build may come again. | `TestUse` |
| `keep.sh` works when `core` cannot: it turns a version back by itself and needs no records. | `try-keep.sh` for turning back; otherwise the regular look |
| `keep.sh` and `internal/versions/versions.go` mean the same by `current`, `next` and `failed`. Each is tested with a stand-in for the other. Differ about `failed`, and a version that cannot start is tried for ever. | `core/trial.py` |
| `core use` brings in only the build; `keep.sh` and `tell` change only with `keep.sh install`. So a new `core` has to work with the older two. | `core/bring-in.sh`, with which a version comes in, says when they differ; otherwise the regular look |
| `core use` asks for no trial, because it is also the way back. `core/bring-in.sh` tries the new version with the one in use first. | Whoever brings a version in |
| The pause outlives the program. | `TestPauseLastsUntilResume` |
| Only `keep.sh install` says where copies go. A place in the code, and every trial writes among the real ones. | The regular look |
| Whatever the loop calls ends by itself: a copy that hangs holds up every new version. | The regular look |

## Why it is so
- **A script turns a version back, not `core`:** one that cannot start cannot do it. Nor does macOS start `core`: its permission to read the user's folders hangs on the helper that runs the script, which must not end with each version.
- **A version counts as up after ten seconds, not at once.** One that cannot read the records ends in its first seconds.
- **At night the whole home is copied, not a list of what matters,** which somebody would have to keep.
- **Before a new version only the records are copied.** Going back needs nothing else. Five stay, or the version that mends a fault could push out the copy from before it.
- **One loop for copies and versions,** so they never meet. The price: a version waits for a copy under way.
- **`tell` alone knows how often the user is told.** At first `core` and `keep.sh` each had a rule for it.

## What was left out
| Left out | Time for it |
|---|---|
| Clearing away old versions, 27 MB each | When they take 1 GB. Not one from which a turn still runs |
| Telling somebody that a nightly copy is missing; `core use` shows the last | When one was missing for days unnoticed |
| Noticing a version that hangs. By hand: `pkill -f 'core serve'`; `keep.sh` then turns back one on trial | When one has hung |
