# Housekeeping

## What it is for
Housekeeping owns pauses, versions, backups and notifications when agents cannot reach the user. It hides trials, rollback, macOS restarts (`keep.sh`), backup times and places. See `Door` in `housekeeping.go`.

## What is fixed
The regular look: review after every 15 changes.

| Fixed | Who checks it |
|---|---|
| The file `next` is written last, after build and records are copied: from then on `keep.sh` starts the new version. | `TestUse` |
| `failed` counts only if it names the `Folder` of this exchange. Nothing clears it, and the same build may come again. | `TestUse` |
| `keep.sh` works when `core` cannot: it turns a version back by itself and needs no records. | `try-keep.sh` for turning back; otherwise the regular look |
| `keep.sh` and `internal/versions/versions.go` mean the same by `current`, `next` and `failed`. Each is tested with a stand-in for the other. Differ about `failed`, and a version that cannot start is tried for ever. | `core/trial.py` |
| `core use` brings in only the build; `keep.sh` and `tell` change only with `keep.sh install`. So a new `core` has to work with the older two. | `core/bring-in.sh` says when they differ; otherwise the regular look |
| Within one conversation generation: `core/bring-in.sh` after trial, `core use` alone to go back. | Whoever switches |
| A fresh tester must end the script's item with done within three minutes. Otherwise go back unless paused. | `core/bring-in.sh`, running under the previous version |
| Cross generations only with exchange.sh (8439) under [Agents' conditions](../agents/architecture.md). From later builds return within generation 2 to 629863c5, then run **exchange.sh back** to reach 4bb037c3. GOOD does not verify instructions. Jumping straight to 9441ace risks acting on mail without them. | Whoever switches |
| A pause outlives the program and a way back. | `TestPauseLastsUntilResume` |
| Only `keep.sh install` says where copies go. A place in the code, and every trial writes among the real ones. | The regular look |
| Whatever the loop calls ends by itself: a copy that hangs holds up every new version. | The regular look |

## Why it is so
- **A script turns a version back, not `core`:** one that cannot start cannot do it. Nor does macOS start `core`: its permission to read the user's folders hangs on the helper that runs the script, which must not end with each version.
- **A version counts as up after ten seconds.** One that cannot read the records ends sooner.
- **Copying the whole home nightly** avoids maintaining a list. Only the version in use goes along.
- **Packs stay in `cache` until their contents change.** Even on retries only new packs need sending. Without unpacking instructions in `keep.sh` nothing is packed.
- **A missing copy shows in `core list` by its age:** a try that hangs or never began leaves no error.
- **Before a new version only the records need copying.** No version or copy goes until the user has said when (2357).
- **One loop for copies and versions** prevents overlap. A version waits for a copy.
- **`tell` alone knows how often the user is told.** At first `core` and `keep.sh` each had a rule for it.

## What was left out
| Left out | Time for it |
|---|---|
| Noticing a version that hangs. By hand: `pkill -f 'core serve'`; `keep.sh` then turns back one on trial | When one has hung |
| Clearing old versions and copies away; Git has it | When the user has said |
