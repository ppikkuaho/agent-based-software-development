# GUI 2

GUI 2 lets a person direct software projects in conversation. They talk to a project's manager, an agent in a terminal. Once they give the go-ahead, a factory of agents designs, plans, builds, checks, merges and reviews the work, and the manager tells them what matters.

The guiding question for every change, from [How we build here](docs/principles.md): how little software do intelligent, capable agents need? GUI 2 records decisions, starts the agent whose turn it is, and tells each agent once what it cannot notice by itself. It does not steer how agents work.

## Where things are

| Folder | What it does |
|---|---|
| `cmd/gui2` | The command the person and most agents use. `gui2 --help`; `--help` works after every action |
| `cmd/gui2/status.go` | `gui2 status WORKSPACE`: one page for a person on how the project stands now, in words. What it says comes from `internal/standing`. It works in any terminal, also with the manager stopped or production paused, and changes nothing |
| `cmd/gui2/summary.go` | `gui2 summary WORKSPACE`: prints the key figures of a project, or with `--all` of every project. With `--records` it gives what they rest on as one JSON object: the history, the tokens of each conversation and each change handed in for main. It changes nothing |
| `cmd/dev` | The command of an implementer: submit, wait for an answer |
| `cmd/gui2-helper` | The program that macOS starts for `keeper.sh`. It only runs a script and waits, so that a permission of macOS is GUI 2's own |
| `internal/project` | A project, its manager and its documents |
| `internal/work` | What is released, assigned, submitted, accepted and found, in one SQLite database per project. Every rule about it lives here, and nowhere else |
| `internal/sessions` | Starting and resuming conversations in Freehand, the agent program |
| `internal/sessions/freehand` | Our changes to Freehand 5415e45: two patches, `gui2.py` (messages, steering files) and `claude.py` (Claude through the installed `claude` program) |
| `internal/execution` | Runs agents and decides who is told what, and when. `notices.go` has every automatic message, `roles.go` every role |
| `internal/standing` | How a project stands: what the others say at about the same moment, and the conclusion: not begun, paused, finished, running or stopped |
| `internal/figures` | The key figures, each in a file of its own with its definition |
| `internal/development` | The worktrees of tickets and reviews |
| `internal/merging` | The one way to main: joins a submitted commit with main, runs the checks that `pipeline.json` names, moves main and records it |

Imports go one way: work → project; sessions → project; development → project; merging → project, work; figures → merging, project, sessions, work; execution → development, merging, project, sessions, work; standing → execution, project, work.

## Build and test

- `go build ./... && go vet ./... && go test ./...`.
- `dev submit` checks the commit together with the current main and merges it. The checks are in `pipeline.json`: here `go`, the line above without the build, and `freehand`, the tests of our changes to Freehand. Each gets only the files it names, and one that has passed for the same files is not run again. `gui2 submit WORKSPACE REVISION` does the same for a commit without a ticket.
- `./build.sh FOLDER` makes a complete build, with Freehand and its patches, in a new folder. It needs `FREEHAND` and `PYTHON`; see its head.
- `internal/sessions/freehand/tests/test.sh FOLDER` runs the tests of our changes to Freehand against such a build. The check `freehand` does both, through `check.sh` there, so these tests run before every merge that touches a file they use. It does not show what only macOS does differently, such as the login in the Keychain; a real start on the Mac does.
- `use.sh BUILD` puts a complete build into use as a copy in `~/.local/share/gui2/app`; with the folder of an earlier one there it goes back. `keeper.sh`, the helper, is started by macOS every minute once it is installed. It turns back a build that cannot start an agent and leaves the reason in `app/bad-COMMIT`. Then it runs `gui2 continue` for every project, so production goes on after a crash or a restart; a paused project stays paused. Both work on `$HOME`, so never try them with the real one: `python3 trials/use.py` shows what they do, in a home of its own, in half a minute.
- `sh keeper.sh install` puts the helper in place. It says first what macOS may ask, and then whether the helper can read all projects or which folder it cannot; `sh keeper.sh remove` takes it away. Agents that run go on in both cases. After each run `~/.local/share/gui2/keeper.txt` says for each project whether its folder can be read, and if not, why. A project whose folder macOS does not let it read is not started, and goes on when a person opens it. An agent never installs it on the owner's Mac.
- `copy.sh` keeps a copy of all projects on `srv1`, one for each night in `~/backups/gui2/nightly/DATE`, the last seven. macOS starts it every ten minutes once `sh copy.sh install` was run; `sh copy.sh remove` takes it away. An agent never installs it on the owner's Mac. The copy is made at the first start after 03:00 at which `srv1` answers. `~/.local/share/gui2/copy.txt` has the date of the last good copy, or of the first failure if there was none, what could not be read for it, and the reason if a later one failed; `copy.log` beside it has the whole output of failures. `python3 trials/nightly.py BUILD` copies a small production, deletes it, restores it and lets it go on, with stand-ins for `srv1` and for macOS, in a minute.
- The build that runs this project is not the one in the worktree. A change takes effect only when a new build is put into use. That needs no pause: a turn that is under way ends on its build, and what starts afterwards is of the new one.
- Never run a build from a worktree on this project, or on any other that is in use. Opening a project adds that build's tables and columns to its records, and they stay there, also if the change is never merged. Try changes on a throwaway project with a `HOME` of its own, as the tests do.
- `python3 trials/story.py BUILD` takes a complete build through a whole small production, from the go-ahead to both reviews, with scripted agents and in a folder of its own. It needs half a minute. `python3 trials/crash.py BUILD` kills everything of its trial at three moments of a merge and then only runs `keeper.sh` once; every change has to get to main exactly once. It needs one to two minutes. `python3 trials/switch.py BUILD` puts another build into use during a turn and during a merge, in half a minute. `python3 trials/start.py BUILD` lets the installed Claude, with the real login, run one command of the build as the architect of a trial, in ten seconds and for two small answers. `python3 trials/into_use.py BUILD` shows which versions come into use by themselves, with `use.sh` and `keeper.sh` in a home of its own, in three minutes. `python3 trials/records.py BUILD EARLIER` lets both builds open and write a copy of the records of every project on this Mac, in five seconds; no row that was there may change, and EARLIER has to read the same as before. `python3 trials/two.py BUILD` has two projects in one home, whose managers are started and spoken to in a terminal that nobody sees, and changes the build under both, in a minute. `python3 trials/planners.py BUILD` has three designs planned at the same time, each by its own planner, then a new version of one and a fourth design, in half a minute to a minute. `python3 trials/limit.py BUILD` takes Claude away from everybody in the middle of a production, by a used-up plan and by a lost login, and `python3 trials/disk.py BUILD` fills the disk during a merge and a submission, on a small image of its own; afterwards everything has to go on without help. Each needs five minutes, nearly all of it waiting. For a trial of your own write a few lines with `trials/kit.py`; its head has an example, and says how a trial asks real models. If agents of the trial build GUI 2 itself, call `compiled()` after `begin()`: otherwise each trial compiles sqlite and everything else anew. It ends with 0 for a pass, 75 if it could not judge, anything else for a failure.
- `python3 trials/sandbox.py` tries the border of the sandbox (`internal/sessions/sandbox.sb`) from inside, in seconds. Whoever finds a gap adds a line to it; with `--without` it shows that each line works without the rules. A trial with `trials/kit.py` can start one only if it says `SANDBOX = True` before it imports the kit: macOS takes no second rules behind the kit's own, so `sandbox-exec` is then let out of them. `python3 trials/closed.py BUILD` takes implementers in the sandbox to main, in two to three minutes: one, built by a listed model, tries to get out, one was at work before, and one follows another, also after the list has been emptied. It is the long test `border`; `closed` is a Go test of `dev run` in the sandbox. `python3 trials/maker.py BUILD` has a ticket built by a model of another maker, a scripted service, which answers nobody three times, and searches everything it got for names and history. It needs three to six minutes.
- `python3 trials/practice.py BUILD LIST N` makes a practice project from our own repository at an earlier commit and has the first N tickets of LIST built there once more, by a script that hands in our own change, in two to four minutes for three. `--copy FOLDER` keeps what `compare.py` reads, also after a failure or a kill. With `--model M --effort E` the project's list has that model in the sandbox and each order names it; with `--real` too the installed Claude builds, on the owner's plan, and all others stay scripted, also the reviews. `--maker NAME` beside them is for a model of another maker: the implementers ask it through the login NAME, with `--real` that of GUI 2's own Freehand home, which has to have a key, and without it a scripted service of the trial. `python3 trials/practice.py BUILD trials/practice.json 10 --places 10 --model M --effort E --real --copy FOLDER` takes longer than ten minutes; start it detached and end it with `kill PID`. Its function `practice` does the same for a scenario with another implementer; its head has an example.
- `python3 trials/compare.py LIST AUTHORITY.GIT [WORK.SQLITE]` compares the results of a practice project with our own versions of the same tickets: one JSON line for each, or with `--table` one table by kind and size. Our tests run on each result in the sandbox, so nobody has to read those that pass. "Does not fit" and "NotCompared" are no verdict. `python3 trials/compare_test.py` tries it on a made-up project, in one to three minutes.
- `go run trials/workers.go srv1 laptop` tries the border of a check on workers of the pool from inside, with workers and folders of its own there, in three to four minutes for each machine. Whoever finds a gap adds a line to `tries`.
- `GUI2_INPUTS=~/.local/share/gui2/inputs sh trials/uncached.sh` runs `go vet`, all Go tests and the tests of our changes to Freehand on this Mac, from a clean checkout and with an empty compile cache.
- An agent gives the command that runs a trial a limit of ten minutes (`timeout_s` 600): at its limit, 120 seconds by default, the command is killed and the trial cannot clean up. If it was cut off all the same, end the processes that belong to the trial's folder, which its first line names, and remove that folder by its exact path.
- A trial shows nothing on the person's screen. Use `trials/kit.py`, which refuses windows; start a manager with its `window()`.
- In such a trial, end only processes that you started, by their number or by the path of your trial folder. Never by name alone (`pkill -x dev`, `killall`): that ends the work of others.
- Disk space is short.
- A trial against the real pool asks it at most one question every few seconds, and never in a loop without a pause. Every `offload` command is such a question. The pool's machines also do other work, and a trial has overloaded one until it refused connections (2026-12-24).

## After the loss of this Mac

The new Mac needs the same user name and home, because the records name folders by their full path, and `ssh srv1` without a password. `copy.sh` itself is in the copy of this project:

```
ssh srv1 ls backups/gui2/nightly                    # a folder with .part is not whole
scp 'srv1:backups/gui2/nightly/DATE/projects/PROJECT*/authority.bundle' .
git clone -b main authority.bundle gui2 && sh gui2/copy.sh restore DATE
```

It refuses if one of the projects is there already. Every project then has its code, records, conversations and documents as in that night. What a copy does not have:

- Claude's login: sign in anew. Freehand's `config.json`: make it again. What a build needs from outside: `sh gui2/inputs.sh ~/.local/share/gui2/inputs` fetches it; its head says which programs that takes. Then make a build with `build.sh`, and `use.sh`, `keeper.sh install` and `copy.sh install`.
- What was not committed. The worktrees are made again from the last commit in each, and each agent goes on there, one in the sandbox from the last commit that it handed in; if one cannot, its ticket is given out again with `gui2 plan reassign`. Of a project's own folder only main and `.gui2` come back, not other branches or changed files.
- The output of earlier runs and checks (`execution-*`, `runs/`, `merging/`).

## Documents

- `docs/principles.md`: the principles behind that question. Read it before you design anything.
- `docs/requirements.md`, `docs/functional-design.md`, `docs/factory-design.md`, `docs/architecture.md`: what GUI 2 is for and how it is meant to work. The parts of the architecture on one component are in `architecture.md` in its folder under `internal`; `docs/architecture.md` leads to them.
- `docs/planned-work.md`: what is planned and not built, what was dropped on purpose, and what is the owner's to decide.
- `docs/history/first-version.md`: the record of building the first version, 800 lines, no longer kept. Read it only to trace a decision that another document cites from it as "Roadmap".
