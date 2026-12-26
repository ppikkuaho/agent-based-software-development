# GUI 2

GUI 2 lets a person direct software projects in conversation. They talk to a project's manager, an agent in a terminal. Once they give the go-ahead, a factory of agents designs, plans, builds, checks, merges and reviews the work, and the manager tells them what matters.

The guiding question for every change, from [How we build here](docs/principles.md): how little software do intelligent, capable agents need? GUI 2 records decisions, starts the agent whose turn it is, and tells each agent once what it cannot notice by itself. It does not steer how agents work.

## Where things are

| Folder | What it does |
|---|---|
| `core` | The new version of GUI 2, a Go module of its own. Its parts: `agents` starts and continues agents and brings them messages; `commands` takes what the person and the agents ask for; `documents` keeps the person's words, designs, tickets and roles; `housekeeping` has the pause, the version in use and the backup; `machines` knows where things run and when this Mac is full; `mergequeue` lets only tested code onto main; `storage` keeps the records and files of every part; `tracker` knows what is open and who is next. `number` is only a small package they share. The other rows, `cmd/` and `internal/`, are the program before it, kept for the way back, except `cmd/gui2-helper`, with which macOS also starts `core` |
| `cmd/gui2` | The command the person and most agents use. `gui2 --help`; `--help` works after every action |
| `cmd/gui2/status.go` | `gui2 status WORKSPACE`: one page for a person on how the project stands now, in words. What it says comes from `internal/standing`. It works in any terminal, also with the manager stopped or production paused, and changes nothing |
| `cmd/dev` | The command of an implementer: submit, wait for an answer |
| `cmd/gui2-helper` | The program that macOS starts for `keeper.sh`. It only runs a script and waits, so that a permission of macOS is GUI 2's own |
| `internal/project` | A project, its manager and its documents |
| `internal/work` | What is released, assigned, submitted, accepted and found, in one SQLite database per project. Every rule about it lives here, and nowhere else |
| `internal/sessions` | Starting and resuming conversations in Freehand, the agent program |
| `internal/sessions/freehand` | Our changes to Freehand 5415e45: two patches, `gui2.py` (messages, steering files) and `claude.py` (Claude through the installed `claude` program) |
| `internal/execution` | Runs agents and decides who is told what, and when. `notices.go` has every automatic message, `roles.go` every role |
| `internal/standing` | How a project stands: what the others say at about the same moment, and the conclusion: not begun, paused, finished, running or stopped |
| `internal/development` | The worktrees of tickets and reviews |
| `internal/merging` | The one way to main: joins a submitted commit with main, runs the checks that `pipeline.json` names, moves main and records it |

Imports go one way: work → project; sessions → project; development → project; merging → project, work; execution → development, merging, project, sessions, work; standing → execution, project, work.

## Build and test

- `go build ./... && go vet ./... && go test ./...`.
- `dev submit` checks the commit together with the current main and merges it. The checks are in `pipeline.json`: here `go`, the line above without the build, and `freehand`, the tests of our changes to Freehand. Each gets only the files it names, and one that has passed for the same files is not run again. `gui2 submit WORKSPACE REVISION` does the same for a commit without a ticket.
- `./build.sh FOLDER` makes a complete build, with Freehand and its patches, in a new folder. It needs `FREEHAND` and `PYTHON`; see its head.
- `internal/sessions/freehand/tests/test.sh FOLDER` runs the tests of our changes to Freehand against such a build. The check `freehand` does both, through `check.sh` there, before each merge that changes Freehand's files or `build.sh`. It has only those files, so it leaves out the tests that call `gui2`; `trials/uncached.sh` runs all of them once a day. It does not show what only macOS does differently, such as the login in the Keychain; a real start on the Mac does.
- `use.sh BUILD` puts a complete build into use as a copy in `~/.local/share/gui2/app`; with the folder of an earlier one there it goes back. `keeper.sh`, the helper, is started by macOS every minute once it is installed. It turns back a build that cannot start an agent and leaves the reason in `app/bad-COMMIT`. Then it runs `gui2 continue` for every project, so production goes on after a crash or a restart; a paused project stays paused. Both work on `$HOME`, so never try them with the real one: `python3 trials/use.py` shows what they do, in a home of its own.
- `sh keeper.sh install` puts the helper in place. It says first what macOS may ask, and then whether the helper can read all projects or which folder it cannot; `sh keeper.sh remove` takes it away. Agents that run go on in both cases. After each run `~/.local/share/gui2/keeper.txt` says for each project whether its folder can be read, and if not, why. A project whose folder macOS does not let it read is not started, and goes on when a person opens it. An agent never installs it on the owner's Mac.
- `copy.sh` keeps a copy of all projects on `srv1`, one for each night in `~/backups/gui2/nightly/DATE`, the last seven. macOS starts it every ten minutes once `sh copy.sh install` was run; `sh copy.sh remove` takes it away. An agent never installs it on the owner's Mac. The copy is made at the first start after 03:00 at which `srv1` answers. `~/.local/share/gui2/copy.txt` has the date of the last good copy, or of the first failure if there was none, what could not be read for it, and the reason if a later one failed; `copy.log` beside it has the whole output of failures.
- The build that runs this project is not the one in the worktree. A change takes effect only when a new build is put into use. That needs no pause: a turn that is under way ends on its build, and what starts afterwards is of the new one.
- Never run a build from a worktree on this project, or on any other that is in use. Opening a project adds that build's tables and columns to its records, and they stay there, also if the change is never merged. Try changes on a throwaway project with a `HOME` of its own, as the tests do.
- The programs in `trials/` try a complete build or one part of it. Each says at its head how it is started, what it shows, what it needs and how long it takes: `head -4 trials/*.py trials/*.go trials/*.sh`. BUILD is the folder of a complete build, and a `.py` is started with `python3 trials/NAME.py`. For a trial of your own use `trials/kit.py`. A new program is described at its own head and not here.
- An agent gives the command that runs a trial a limit of ten minutes (`timeout_s` 600): at its limit, 120 seconds by default, the command is killed and the trial cannot clean up. If it was cut off all the same, end the processes that belong to the trial's folder, which its first line names, and remove that folder by its exact path.
- A trial shows nothing on the person's screen. Use `trials/kit.py`, which refuses windows; start a manager with its `window()`.
- In such a trial, end only processes that you started, by their number or by the path of your trial folder. Never by name alone (`pkill -x dev`, `killall`): that ends the work of others.
- `core/`, the new version, has its checks in `project.json`; core runs them before each change gets to main, those whose `uses` the change has touched. That of `core/` is `core/check.sh`: the tests of the parts and, beside them, `core/trial.py`, which tries the whole program with scripted agents. A new version comes in with `sh core/bring-in.sh COMMIT`, which first tries the exchange from the version in use and back. One more is started by hand, before a version comes into use and in a look at everything together: `core run 'python3 core/grown.py'`, how quick core is with 10,000 runs in its records. Their heads say more.
- Disk space is short.
- A trial against the real pool asks it at most one question every few seconds, and never in a loop without a pause. Every `offload` command is such a question. The pool's machines also do other work, and a trial has overloaded one until it refused connections (2026-12-24).

## After the loss of this Mac

The new Mac needs the same user name and home, because the records name folders by their full path, and `ssh srv1` without a password. `copy.sh` itself is in the copy of this project:

```
ssh srv1 ls backups/gui2/nightly                    # a folder with .part is not whole
scp 'srv1:backups/gui2/nightly/DATE/projects/PROJECT*/authority.bundle' .
git clone -b main authority.bundle gui2 && sh gui2/copy.sh restore DATE
```

It refuses if one of the projects is there already. Every project then has its code, records, conversations and documents as in that night. The rest is made in this order. Do not run `gui2 resume` yet.

1. A build. The head of `inputs.sh` says which programs it needs; `build.sh` also needs a "Developer ID Application" certificate. `use.sh` needs an earlier build to be in use, so the first one is linked by hand:

   ```
   cd gui2; G=~/.local/share/gui2; C=$(git rev-parse HEAD | cut -c1-12)
   sh inputs.sh $G/inputs && mkdir -p $G/app
   FREEHAND=$G/inputs/FreeHand-5415e45.zip PYTHON=$G/inputs/python/bin/python ./build.sh $G/app/$C
   ln -s $C $G/app/current && sh use.sh $G/app/$C
   ```
2. The pause, before `keeper.sh install` and `gui2 resume`: each of them lets production go on, with all agents that were at work in that night. For each project, in a plain terminal, with MANAGER (`Manager.ID`) and WORKSPACE (`Workspace`) from its file `~/.local/share/gui2/projects/.*.json`:

   ```
   FREEHAND_SESSION=$HOME/.local/share/gui2/freehand/sessions/MANAGER ~/.local/share/gui2/app/current/gui2 prepared pause WORKSPACE
   ```
3. `sh keeper.sh install` and `sh copy.sh install`.
4. The pinned Claude, without which no agent starts. Install Claude Code 2.1.357, then copy it to where every conversation looks for it. Another version should do as well; nobody has tried it.

   ```
   cd ~/.local/share/gui2 && mkdir -p program/2.1.357
   cp -R ~/.local/share/claude/versions/bundles/2.1.357@*/claude.app program/2.1.357/
   ln -s program/2.1.357/claude.app/Contents/MacOS/claude claude-program
   ```
5. Freehand's `~/.local/share/gui2/freehand/config.json`, with full paths: `{"provider": "claude", "claude": {"program": "/Users/NAME/.local/share/gui2/claude-program", "config_dir": "/Users/NAME/.local/share/gui2/claude"}}`. Add saved connections to other makers again, and their keys to the keychain. Sign in with `CLAUDE_CONFIG_DIR=$HOME/.local/share/gui2/claude ~/.local/share/gui2/claude-program auth login`.
6. `~/.local/share/gui2/app/current/gui2 resume WORKSPACE`, and look. To let production go on, tell the manager, or give the command of step 2 with `resume` in place of `pause`.

What a copy does not have, besides what these steps make again:

- What was not committed. The worktrees are made again from the last commit in each, and each agent goes on there, one in the sandbox from the last commit that it handed in; if one cannot, its ticket is given out again with `gui2 plan reassign`. Of a project's own folder only main and `.gui2` come back, not other branches or changed files.
- The output of earlier runs and checks (`execution-*`, `runs/`, `merging/`).

## Documents

- `docs/principles.md`: the principles behind that question. Read it before you design anything.
- `docs/requirements.md`, `docs/functional-design.md`, `docs/factory-design.md`, `docs/architecture.md`: what GUI 2 is for and how it is meant to work. The parts of the architecture on one component are in `architecture.md` in its folder under `internal`; `docs/architecture.md` leads to them.
- `docs/planned-work.md`: what is planned and not built, what was dropped on purpose, and what is the owner's to decide.
- `docs/history/first-version.md`: the record of building the first version, 800 lines, no longer kept. Read it only to trace a decision that another document cites from it as "Roadmap".
